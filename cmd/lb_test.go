package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bab-sh/bab/internal/babfile"
	"gopkg.in/yaml.v3"
)

func TestBuildLazyBabfileYAML(t *testing.T) {
	tests := []struct {
		name   string
		tasks  []*lazyTask
		want   []string // substrings that must appear in the YAML output
		wantEr bool
	}{
		{
			name: "single task with all fields",
			tasks: []*lazyTask{
				{Name: "build", Desc: "Build the project", Run: []string{"go build"}, Dir: "./frontend"},
			},
			want: []string{
				"tasks:",
				"build:",
				"desc: Build the project",
				"run:",
				"- cmd: go build",
				"dir: ./frontend",
			},
		},
		{
			name: "multiple tasks sorted alphabetically",
			tasks: []*lazyTask{
				{Name: "zebra", Run: []string{"echo zebra"}},
				{Name: "alpha", Run: []string{"echo alpha"}},
			},
			want: []string{
				"tasks:",
				"alpha:",
				"zebra:",
				"- cmd: echo alpha",
				"- cmd: echo zebra",
			},
		},
		{
			name: "task without optional desc and dir",
			tasks: []*lazyTask{
				{Name: "test", Run: []string{"go test"}},
			},
			want: []string{
				"tasks:",
				"test:",
				"- cmd: go test",
			},
			// desc and dir must be omitted (omitempty)
			wantEr: false,
		},
		{
			name:   "empty task list",
			tasks:  []*lazyTask{},
			want:   []string{"tasks: {}"},
			wantEr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := buildLazyBabfileYAML(tt.tasks)
			if tt.wantEr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("buildLazyBabfileYAML() unexpected error: %v", err)
			}

			content := string(out)
			for _, want := range tt.want {
				if !strings.Contains(content, want) {
					t.Errorf("YAML missing %q:\n%s", want, content)
				}
			}

			// round-trip: the YAML must be parseable back into our schema
			var schema yamlSchema
			if err := yaml.Unmarshal(out, &schema); err != nil {
				t.Fatalf("produced YAML is not parseable: %v", err)
			}
			if len(schema.Tasks) != len(tt.tasks) {
				t.Errorf("schema.Tasks = %d, want %d", len(schema.Tasks), len(tt.tasks))
			}
		})
	}
}

func TestTaskNameRE(t *testing.T) {
	valid := []string{
		"build",
		"test",
		"my-task",
		"task_1",
		"test:unit",
		"ci:lint:fix",
		"a",
		"A",
		"0",
	}
	invalid := []string{
		"",
		":build",
		"build:",
		"a::b",
		"a b",
		"a.b",
		"a/b",
		"task!",
		"task@",
	}

	for _, name := range valid {
		if !taskNameRE.MatchString(name) {
			t.Errorf("taskNameRE.MatchString(%q) = false, want true (valid name)", name)
		}
	}
	for _, name := range invalid {
		if taskNameRE.MatchString(name) {
			t.Errorf("taskNameRE.MatchString(%q) = true, want false (invalid name)", name)
		}
	}
}

func TestTaskNameREMatchesBabfilePattern(t *testing.T) {
	// The LazyBab validation regex must be identical to the pattern used by
	// internal/babfile so that LazyBab-created names are accepted everywhere.
	if taskNameRE.String() != babfile.TaskNamePattern {
		t.Errorf("taskNameRE = %q, want %q (internal/babfile.TaskNamePattern)", taskNameRE.String(), babfile.TaskNamePattern)
	}
}

func TestLoadExistingTasks(t *testing.T) {
	babfileYAML := `tasks:
  build:
    desc: Build the project
    dir: ./frontend
    run:
      - cmd: go build
  test:
    run:
      - cmd: go test ./...
      - cmd: go vet ./...
  lint:
    desc: Run linter
    run:
      - cmd: npm run lint`

	tmpDir := t.TempDir()
	babfilePath := filepath.Join(tmpDir, "Babfile.yml")
	if err := os.WriteFile(babfilePath, []byte(babfileYAML), 0600); err != nil {
		t.Fatalf("failed to create test Babfile: %v", err)
	}

	tasks, err := loadExistingTasks(babfilePath)
	if err != nil {
		t.Fatalf("loadExistingTasks() unexpected error: %v", err)
	}

	if len(tasks) != 3 {
		t.Fatalf("loadExistingTasks() = %d tasks, want 3", len(tasks))
	}

	byName := make(map[string]*lazyTask, len(tasks))
	for _, t := range tasks {
		byName[t.Name] = t
	}

	build, ok := byName["build"]
	if !ok {
		t.Fatal("expected task 'build'")
	}
	if build.Desc != "Build the project" {
		t.Errorf("build.Desc = %q, want %q", build.Desc, "Build the project")
	}
	if build.Dir != "./frontend" {
		t.Errorf("build.Dir = %q, want %q", build.Dir, "./frontend")
	}
	if len(build.Run) != 1 || build.Run[0] != "go build" {
		t.Errorf("build.Run = %v, want [%q]", build.Run, "go build")
	}

	test, ok := byName["test"]
	if !ok {
		t.Fatal("expected task 'test'")
	}
	if len(test.Run) != 2 || test.Run[0] != "go test ./..." || test.Run[1] != "go vet ./..." {
		t.Errorf("test.Run = %v, want [%q %q]", test.Run, "go test ./...", "go vet ./...")
	}

	lint, ok := byName["lint"]
	if !ok {
		t.Fatal("expected task 'lint'")
	}
	if lint.Desc != "Run linter" {
		t.Errorf("lint.Desc = %q, want %q", lint.Desc, "Run linter")
	}
}

func TestLoadExistingTasks_EmptyTasks(t *testing.T) {
	tmpDir := t.TempDir()
	babfilePath := filepath.Join(tmpDir, "Babfile.yml")
	if err := os.WriteFile(babfilePath, []byte("vars:\n  foo: bar\n"), 0600); err != nil {
		t.Fatalf("failed to create test Babfile: %v", err)
	}

	tasks, err := loadExistingTasks(babfilePath)
	if err != nil {
		t.Fatalf("loadExistingTasks() on file without tasks unexpected error: %v", err)
	}
	if len(tasks) != 0 {
		t.Errorf("loadExistingTasks() on file without tasks = %d tasks, want 0", len(tasks))
	}
}

func TestLoadExistingTasks_MissingFile(t *testing.T) {
	_, err := loadExistingTasks(filepath.Join(t.TempDir(), "nonexistent.yml"))
	if err == nil {
		t.Error("loadExistingTasks() on missing file expected error, got nil")
	}
}

func TestBuildLazyBabfileYAML_MergesExistingAndNew(t *testing.T) {
	tasks := []*lazyTask{
		// Existing task carried over
		{Name: "build", Desc: "Build the project", Run: []string{"go build"}, Dir: "./frontend"},
		// New task added by the wizard
		{Name: "test", Run: []string{"go test ./..."}},
	}

	out, err := buildLazyBabfileYAML(tasks)
	if err != nil {
		t.Fatalf("buildLazyBabfileYAML() unexpected error: %v", err)
	}

	content := string(out)
	for _, want := range []string{
		"tasks:",
		"build:",
		"desc: Build the project",
		"dir: ./frontend",
		"- cmd: go build",
		"test:",
		"- cmd: go test ./...",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("merged YAML missing %q:\n%s", want, content)
		}
	}

	// Round-trip: must be parseable and contain both tasks
	var schema yamlSchema
	if err := yaml.Unmarshal(out, &schema); err != nil {
		t.Fatalf("produced YAML is not parseable: %v", err)
	}
	if len(schema.Tasks) != 2 {
		t.Errorf("schema.Tasks = %d, want 2", len(schema.Tasks))
	}
	if _, ok := schema.Tasks["build"]; !ok {
		t.Error("merged YAML missing existing task 'build'")
	}
	if _, ok := schema.Tasks["test"]; !ok {
		t.Error("merged YAML missing new task 'test'")
	}
}
