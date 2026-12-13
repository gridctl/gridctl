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
	quickStartExample   = "examples/getting-started/quick-start.yaml"
	quickStartCmdsMark  = "<!-- quick-start:commands -->"
	quickStartCallsMark = "<!-- quick-start:tools -->"
	quickStartStopMark  = "<!-- quick-start:cleanup -->"
)

// readmeBlock returns the command block following a unique README marker.
func readmeBlock(t *testing.T, readme, marker string) string {
	t.Helper()
	start := strings.Index(readme, marker)
	if start < 0 {
		t.Fatalf("%s: marker %q not found", readmePath, marker)
	}
	if strings.Contains(readme[start+len(marker):], marker) {
		t.Fatalf("%s: marker %q appears more than once", readmePath, marker)
	}
	_, rest, _ := strings.Cut(readme[start:], "\n")
	fence, rest, ok := strings.Cut(rest, "\n")
	if !ok || !strings.HasPrefix(fence, "```") {
		t.Fatalf("%s: marker %q is not followed by a fenced block", readmePath, marker)
	}
	if strings.HasPrefix(rest, "```") {
		t.Fatalf("%s: empty command block after %q", readmePath, marker)
	}
	end := strings.Index(rest, "\n```")
	if end < 0 {
		t.Fatalf("%s: fenced block after %q is not closed", readmePath, marker)
	}
	return rest[:end+1]
}

func readReadme(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("reading %s: %v", readmePath, err)
	}
	return string(data)
}

func loadQuickStartExample(t *testing.T) *config.Stack {
	t.Helper()
	path := quickStartExample
	stack, err := config.LoadStack(filepath.Join("..", "..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("loading %s: %v", path, err)
	}
	return stack
}

func TestQuickStartExampleContract(t *testing.T) {
	if !strings.Contains(readReadme(t), "]("+quickStartExample+")") {
		t.Fatalf("README must link to %s", quickStartExample)
	}
	stack := loadQuickStartExample(t)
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
	path := filepath.Join("..", "..", filepath.FromSlash(quickStartExample))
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
	examplePath := quickStartExample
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
	start := strings.Index(readme, "## Why Gridctl?")
	end := strings.Index(readme, "## Installation")
	if start < 0 || end < 0 || end < start {
		t.Fatalf("%s: Why Gridctl? or Installation heading not found in order", readmePath)
	}
	if strings.Contains(readme[start:end], "code_mode") {
		t.Error("README headline section mentions code_mode")
	}
}

func TestQuickStartReadmeCommands(t *testing.T) {
	readme := readReadme(t)
	start := readmeBlock(t, readme, quickStartCmdsMark)
	tools := readmeBlock(t, readme, quickStartCallsMark)
	cleanup := readmeBlock(t, readme, quickStartStopMark)
	if strings.Index(readme, quickStartCmdsMark) > strings.Index(readme, quickStartCallsMark) ||
		strings.Index(readme, quickStartCallsMark) > strings.Index(readme, quickStartStopMark) {
		t.Fatal("show startup, tool calls, and cleanup in that order")
	}
	if !strings.HasPrefix(start, "gridctl init\ngridctl apply stack.yaml\n") {
		t.Error("Quick Start must deploy the stack generated by gridctl init")
	}
	if strings.Contains(start+tools, "gridctl destroy") || cleanup != "gridctl destroy stack.yaml\n" {
		t.Error("keep teardown in its own block after the demo")
	}
	for _, command := range []string{"gridctl status\n", "gridctl tools search ", "gridctl call ", "gridctl pins list\n"} {
		if strings.Count(start+tools, command) != 1 {
			t.Errorf("expected one Quick Start command matching %q", command)
		}
	}
}
