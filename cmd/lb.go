package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"charm.land/huh/v2"
	"github.com/bab-sh/bab/internal/babfile"
	"github.com/bab-sh/bab/internal/parser"
	"github.com/charmbracelet/log"
	"gopkg.in/yaml.v3"
)

// lbCmdName is the name of the LazyBab command.
const lbCmdName = "lb"

// taskNameRE mirrors internal/babfile.TaskNamePattern so that task names
// created by LazyBab are accepted by the rest of bab without further
// normalization.
var taskNameRE = regexp.MustCompile(babfile.TaskNamePattern)

// --- YAML serialization structs ---
// The internal babfile.Task has Run tagged `yaml:"-"`, so we use our own
// structs to round-trip a LazyBab-generated Babfile.yml.

type yamlCmd struct {
	Cmd string `yaml:"cmd"`
}

type yamlTask struct {
	Desc string    `yaml:"desc,omitempty"`
	Run  []yamlCmd `yaml:"run,omitempty"`
	Dir  string    `yaml:"dir,omitempty"`
}

type yamlSchema struct {
	Tasks map[string]yamlTask `yaml:"tasks"`
}

// lazyTask holds the data collected for a single task during the interactive
// wizard. It is intentionally separate from babfile.Task so the wizard stays
// free of runner concerns.
type lazyTask struct {
	Name string
	Desc string
	Run  []string
	Dir  string
}

func (c *CLI) runLazyBab() error {
	log.Info("LazyBab — interactive task setup", "hint", "Ctrl+C to cancel")

	// --- Determine path (respects --babfile, falls back to ./Babfile.yml) ---
	babfilePath := c.babfile
	if babfilePath == "" {
		wd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("current directory not determinable: %w", err)
		}
		babfilePath = filepath.Join(wd, "Babfile.yml")
	}

	// --- Load existing tasks if a Babfile already exists ---
	var existingTasks []*lazyTask
	if _, statErr := os.Stat(babfilePath); statErr == nil {
		loaded, err := loadExistingTasks(babfilePath)
		if err != nil {
			return fmt.Errorf("loading existing '%s': %w", babfilePath, err)
		}
		existingTasks = loaded
		log.Info("Existing Babfile found", "file", babfilePath, "tasks", len(existingTasks))
	}

	var (
		tasks     []*lazyTask
		taskCount int
	)

	// Carry over existing tasks so they are preserved (not rewritten).
	tasks = append(tasks, existingTasks...)
	taskCount = len(existingTasks)

	for {
		taskCount++
		t, err := collectTask(taskCount)
		if err != nil {
			if errors.Is(err, huh.ErrUserAborted) {
				log.Info("LazyBab cancelled")
				return nil
			}
			return err
		}
		if t == nil {
			// Incomplete entry was skipped by the user.
			continue
		}

		// Reject duplicate task names (existing or newly added) so the
		// generated Babfile stays valid.
		duplicate := false
		for _, existing := range tasks {
			if existing.Name == t.Name {
				duplicate = true
				break
			}
		}
		if duplicate {
			log.Warn("duplicate task name skipped", "name", t.Name)
			continue
		}

		tasks = append(tasks, t)

		addAnother, err := confirmAddAnother()
		if err != nil {
			if errors.Is(err, huh.ErrUserAborted) {
				log.Info("LazyBab cancelled")
				return nil
			}
			return err
		}
		if !addAnother {
			break
		}
	}

	if len(tasks) == 0 {
		log.Warn("no tasks created")
		return nil
	}

	// --- Build YAML: map with real task names as keys ---
	yamlOut, err := buildLazyBabfileYAML(tasks)
	if err != nil {
		return fmt.Errorf("error marshaling YAML: %w", err)
	}

	// --- Write (merges with existing content, does not rewrite) ---
	if err := os.WriteFile(babfilePath, yamlOut, 0o644); err != nil {
		return fmt.Errorf("error writing '%s': %w", babfilePath, err)
	}

	log.Info("LazyBab done", "file", babfilePath, "tasks", len(tasks))
	fmt.Println()
	fmt.Println(string(yamlOut))
	fmt.Println()
	log.Info("Start with: bab --list  or  bab <task-name>")

	return nil
}

// loadExistingTasks reads an existing Babfile and converts its tasks into
// lazyTask entries. Only simple cmd-based run items are carried over; more
// complex run items (prompt, parallel, task, log) are not represented by the
// LazyBab wizard and are dropped with a debug note.
func loadExistingTasks(path string) ([]*lazyTask, error) {
	result, err := parser.Parse(path)
	if err != nil {
		return nil, err
	}

	tasks := make([]*lazyTask, 0, len(result.Tasks))
	for name, task := range result.Tasks {
		lt := &lazyTask{
			Name: name,
			Desc: task.Desc,
			Dir:  task.Dir,
		}
		for _, item := range task.Run {
			if cmd, ok := item.(babfile.CommandRun); ok && strings.TrimSpace(cmd.Cmd) != "" {
				lt.Run = append(lt.Run, cmd.Cmd)
			}
		}
		tasks = append(tasks, lt)
	}
	return tasks, nil
}

// collectTask runs one interactive task-entry form. It returns nil, nil when
// the user submitted an incomplete entry (which is skipped), or a populated
// lazyTask on success.
func collectTask(taskCount int) (*lazyTask, error) {
	defaultName := fmt.Sprintf("task-%d", taskCount)

	var (
		taskName string
		taskCmd  string
		taskDesc string
		taskDir  string
	)

	nameInput := huh.NewInput().
		Title(fmt.Sprintf("Task #%d", taskCount)).
		Placeholder(defaultName).
		Value(&taskName).
		Validate(func(s string) error {
			if strings.TrimSpace(s) == "" {
				return errors.New("task name is required")
			}
			if !taskNameRE.MatchString(strings.TrimSpace(s)) {
				return errors.New("only letters, numbers, -, _ and : are allowed")
			}
			return nil
		})

	cmdInput := huh.NewInput().
		Title("Command").
		Placeholder("e.g. npm install").
		Value(&taskCmd).
		Validate(func(s string) error {
			if strings.TrimSpace(s) == "" {
				return errors.New("command is required")
			}
			return nil
		})

	descInput := huh.NewInput().
		Title("Description (optional)").
		Placeholder("e.g. Install dependencies").
		Value(&taskDesc)

	dirInput := huh.NewInput().
		Title("Directory (optional)").
		Placeholder("./or/absolute/path").
		Value(&taskDir)

	group := huh.NewGroup(nameInput, cmdInput, descInput, dirInput)
	form := huh.NewForm(group)

	if err := form.Run(); err != nil {
		return nil, err
	}

	// Clean values
	taskName = strings.TrimSpace(taskName)
	taskCmd = strings.TrimSpace(taskCmd)
	taskDesc = strings.TrimSpace(taskDesc)
	taskDir = strings.TrimSpace(taskDir)

	if taskName == "" {
		log.Warn("task name is required, skipped")
		return nil, nil
	}
	if taskCmd == "" {
		log.Warn("command is required, skipped")
		return nil, nil
	}

	return &lazyTask{
		Name: taskName,
		Desc: taskDesc,
		Run:  []string{taskCmd},
		Dir:  taskDir,
	}, nil
}

// confirmAddAnother asks whether the user wants to add another task.
func confirmAddAnother() (bool, error) {
	var confirmVal bool
	confirmInput := huh.NewConfirm().
		Title("Add another task?").
		Value(&confirmVal).
		Affirmative("Yes").
		Negative("No")

	group := huh.NewGroup(confirmInput)
	confirmForm := huh.NewForm(group)

	if err := confirmForm.Run(); err != nil {
		return false, err
	}
	return confirmVal, nil
}

// buildLazyBabfileYAML marshals the collected tasks into the LazyBab YAML
// document that is written to the Babfile. Extracted so it can be unit-tested
// without driving the interactive huh forms.
func buildLazyBabfileYAML(tasks []*lazyTask) ([]byte, error) {
	taskMap := make(map[string]yamlTask, len(tasks))
	for _, t := range tasks {
		run := make([]yamlCmd, len(t.Run))
		for i, cmd := range t.Run {
			run[i] = yamlCmd{Cmd: cmd}
		}
		taskMap[t.Name] = yamlTask{
			Desc: t.Desc,
			Run:  run,
			Dir:  t.Dir,
		}
	}

	schema := yamlSchema{Tasks: taskMap}
	return yaml.Marshal(&schema)
}
