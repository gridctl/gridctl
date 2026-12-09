package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/config"
	"gopkg.in/yaml.v3"
)

const (
	readmePath          = "../../README.md"
	quickStartStackMark = "<!-- quick-start:stack "
	quickStartCmdsMark  = "<!-- quick-start:commands -->"
)

// readmeBlock finds the single line starting with marker and returns that
// line (stack markers carry a path) and the body of the fenced block on
// the next line. The body excludes the fence lines and keeps its trailing
// newline.
func readmeBlock(t *testing.T, readme, marker string) (markerLine, body string) {
	t.Helper()
	start := strings.Index(readme, marker)
	if start < 0 {
		t.Fatalf("%s: marker %q not found", readmePath, marker)
	}
	if strings.Contains(readme[start+len(marker):], marker) {
		t.Fatalf("%s: marker %q appears more than once", readmePath, marker)
	}
	rest := readme[start:]
	markerLine, rest, _ = strings.Cut(rest, "\n")
	fence, rest, ok := strings.Cut(rest, "\n")
	if !ok || !strings.HasPrefix(fence, "```") {
		t.Fatalf("%s: marker %q is not followed by a fenced block", readmePath, marker)
	}
	if strings.HasPrefix(rest, "```") {
		return markerLine, ""
	}
	end := strings.Index(rest, "\n```")
	if end < 0 {
		t.Fatalf("%s: fenced block after %q is not closed", readmePath, marker)
	}
	return markerLine, rest[:end+1]
}

func readReadme(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("reading %s: %v", readmePath, err)
	}
	return string(data)
}

// quickStartExamplePath is the repository-relative path the README's
// stack marker names.
func quickStartExamplePath(t *testing.T, readme string) string {
	t.Helper()
	line, _ := readmeBlock(t, readme, quickStartStackMark)
	path := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, quickStartStackMark), "-->"))
	if path == "" {
		t.Fatalf("%s: stack marker names no file", readmePath)
	}
	return path
}

func loadQuickStartExample(t *testing.T) *config.Stack {
	t.Helper()
	path := quickStartExamplePath(t, readReadme(t))
	stack, err := config.LoadStack(filepath.Join("..", "..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("loading %s: %v", path, err)
	}
	return stack
}

func TestQuickStartReadmeMatchesExample(t *testing.T) {
	readme := readReadme(t)
	path := quickStartExamplePath(t, readme)
	_, block := readmeBlock(t, readme, quickStartStackMark)
	file, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	got := strings.TrimSuffix(block, "\n")
	want := strings.TrimSuffix(string(file), "\n")
	if got != want {
		t.Fatalf("README.md Quick Start stack block differs from %s; edit them together.\n--- README.md\n%s\n--- %s\n%s", path, got, path, want)
	}
}

func TestQuickStartExampleContract(t *testing.T) {
	readme := readReadme(t)
	path := filepath.Join("..", "..", filepath.FromSlash(quickStartExamplePath(t, readme)))
	stack, err := config.LoadStack(path)
	if err != nil {
		t.Fatalf("loading %s: %v", path, err)
	}
	if stack.Gateway == nil || stack.Gateway.Security == nil || stack.Gateway.Security.SchemaPinning == nil ||
		stack.Gateway.Security.SchemaPinning.Action != "block" {
		t.Errorf("pin action is not block: %+v", stack.Gateway)
	}
	if stack.NeedsContainerRuntime() {
		t.Error("quick start needs a container runtime")
	}
	if stack.Gateway != nil && stack.Gateway.CodeMode != "" {
		t.Errorf("code_mode = %q, want unset", stack.Gateway.CodeMode)
	}
	if len(stack.MCPServers) != 1 {
		t.Fatalf("servers = %d, want 1", len(stack.MCPServers))
	}
	if got, want := stack.MCPServers[0].Tools, []string{"echo", "get-sum"}; !reflect.DeepEqual(got, want) {
		t.Errorf("tools = %q, want %q", got, want)
	}

	// LoadStack fills a default network name, so read the raw file.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	if _, ok := raw["network"]; ok {
		t.Error("quick start declares a network block")
	}
	if _, ok := raw["networks"]; ok {
		t.Error("quick start declares a networks block")
	}
}

// gatewayThroughTools returns the raw text from the gateway: line through
// the first tools: line, so comment edits in the example must reach the
// init template.
func gatewayThroughTools(t *testing.T, name, text string) string {
	t.Helper()
	start := strings.Index(text, "\ngateway:\n")
	if start < 0 {
		t.Fatalf("%s: no gateway: line", name)
	}
	rest := text[start+1:]
	end := strings.Index(rest, "\n    tools: ")
	if end < 0 {
		t.Fatalf("%s: no tools: line after gateway:", name)
	}
	line, _, _ := strings.Cut(rest[end+1:], "\n")
	return rest[:end+1] + line + "\n"
}

func TestInitScaffoldMatchesQuickStart(t *testing.T) {
	example := loadQuickStartExample(t)
	examplePath := quickStartExamplePath(t, readReadme(t))
	exampleRaw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(examplePath)))
	if err != nil {
		t.Fatal(err)
	}
	exampleSpan := gatewayThroughTools(t, examplePath, string(exampleRaw))
	for _, variant := range []string{"minimal", "skills"} {
		t.Run(variant, func(t *testing.T) {
			dir := t.TempDir()
			var buf bytes.Buffer
			if err := runInit(&buf, dir, "demo", variant, false); err != nil {
				t.Fatalf("runInit: %v", err)
			}
			scaffoldRaw, err := os.ReadFile(filepath.Join(dir, "stack.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if got := gatewayThroughTools(t, "scaffold", string(scaffoldRaw)); got != exampleSpan {
				t.Errorf("init scaffold text from gateway: through tools: differs from %s:\nscaffold:\n%s\nexample:\n%s", examplePath, got, exampleSpan)
			}
			scaffold, err := config.LoadStack(filepath.Join(dir, "stack.yaml"))
			if err != nil {
				t.Fatalf("loading scaffold: %v", err)
			}
			if !reflect.DeepEqual(scaffold.MCPServers, example.MCPServers) {
				t.Errorf("init scaffold servers differ from the quick start example:\nscaffold: %+v\nexample:  %+v", scaffold.MCPServers, example.MCPServers)
			}
			if !reflect.DeepEqual(scaffold.Gateway, example.Gateway) {
				t.Errorf("init scaffold gateway differs from the quick start example:\nscaffold: %+v\nexample:  %+v", scaffold.Gateway, example.Gateway)
			}
		})
	}
}

func TestReadmeHeadlineHasNoCodeMode(t *testing.T) {
	readme := readReadme(t)
	start := strings.Index(readme, "## ⚡️ Why gridctl")
	end := strings.Index(readme, "## 🪛 Install")
	if start < 0 || end < 0 || end < start {
		t.Fatalf("%s: Why gridctl or Install heading not found in order", readmePath)
	}
	if strings.Contains(readme[start:end], "code_mode") {
		t.Error("README headline section mentions code_mode")
	}
}

func TestQuickStartReadmeCommands(t *testing.T) {
	readme := readReadme(t)
	path := quickStartExamplePath(t, readme)
	_, block := readmeBlock(t, readme, quickStartCmdsMark)
	lines := strings.Split(strings.TrimSuffix(block, "\n"), "\n")
	if len(lines) < 2 {
		t.Fatalf("commands block has %d lines", len(lines))
	}
	if first, want := lines[0], "gridctl apply "+path; first != want {
		t.Errorf("first command = %q, want %q", first, want)
	}
	if last, want := lines[len(lines)-1], "gridctl destroy "+path; last != want {
		t.Errorf("last command = %q, want %q", last, want)
	}
	calls := 0
	for _, line := range lines {
		if strings.HasPrefix(line, "gridctl call ") {
			calls++
		}
	}
	if calls != 1 {
		t.Errorf("commands block has %d gridctl call lines, want 1", calls)
	}
}
