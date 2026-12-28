package registry

import (
	"strings"
	"testing"
)

func TestValidateSkillFull_Valid(t *testing.T) {
	skill := &AgentSkill{
		Name:        "valid-skill",
		Description: "A perfectly valid skill",
		State:       StateActive,
	}

	result := ValidateSkillFull(skill)
	if !result.Valid() {
		t.Errorf("expected valid, got errors: %v", result.Errors)
	}
	if len(result.Warnings) != 0 {
		t.Errorf("expected no warnings, got: %v", result.Warnings)
	}
}

func TestValidateSkillFull_MissingName(t *testing.T) {
	skill := &AgentSkill{
		Description: "Missing name",
	}

	result := ValidateSkillFull(skill)
	if result.Valid() {
		t.Error("expected invalid, got valid")
	}
	if !containsSubstring(result.Errors, "name is required") {
		t.Errorf("expected name error, got: %v", result.Errors)
	}
}

func TestValidateSkillFull_NameUppercase(t *testing.T) {
	skill := &AgentSkill{
		Name:        "MySkill",
		Description: "Has uppercase",
	}

	result := ValidateSkillFull(skill)
	if result.Valid() {
		t.Error("expected invalid, got valid")
	}
	if !containsSubstring(result.Errors, "lowercase") {
		t.Errorf("expected lowercase error, got: %v", result.Errors)
	}
}

func TestValidateSkillFull_NameConsecutiveHyphens(t *testing.T) {
	skill := &AgentSkill{
		Name:        "my--skill",
		Description: "Consecutive hyphens",
	}

	result := ValidateSkillFull(skill)
	if result.Valid() {
		t.Error("expected invalid, got valid")
	}
	if !containsSubstring(result.Errors, "consecutive hyphens") {
		t.Errorf("expected consecutive hyphens error, got: %v", result.Errors)
	}
}

func TestValidateSkillFull_NameLeadingTrailingHyphens(t *testing.T) {
	tests := []struct {
		name string
		val  string
	}{
		{name: "leading hyphen", val: "-skill"},
		{name: "trailing hyphen", val: "skill-"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			skill := &AgentSkill{
				Name:        tt.val,
				Description: "Test",
			}
			result := ValidateSkillFull(skill)
			if result.Valid() {
				t.Errorf("expected invalid for name %q", tt.val)
			}
		})
	}
}

func TestValidateSkillFull_NameTooLong(t *testing.T) {
	// 65 characters
	longName := strings.Repeat("a", 65)
	skill := &AgentSkill{
		Name:        longName,
		Description: "Too long name",
	}

	result := ValidateSkillFull(skill)
	if result.Valid() {
		t.Error("expected invalid, got valid")
	}
	if !containsSubstring(result.Errors, "exceeds") {
		t.Errorf("expected length error, got: %v", result.Errors)
	}
}

func TestValidateSkillFull_EmptyDescription(t *testing.T) {
	skill := &AgentSkill{
		Name: "test",
	}

	result := ValidateSkillFull(skill)
	if result.Valid() {
		t.Error("expected invalid, got valid")
	}
	if !containsSubstring(result.Errors, "description is required") {
		t.Errorf("expected description error, got: %v", result.Errors)
	}
}

func TestValidateSkillFull_DescriptionTooLong(t *testing.T) {
	const overLimit = "description exceeds 1024 characters (1025)"
	for _, tc := range []struct {
		name        string
		description string
		wantWarning string
	}{
		{"ASCII at limit", strings.Repeat("a", 1024), ""},
		{"ASCII over limit", strings.Repeat("a", 1025), overLimit},
		{"accented at limit", strings.Repeat("\u00e9", 1024), ""},
		{"accented over limit", strings.Repeat("\u00e9", 1025), overLimit},
		{"CJK at limit", strings.Repeat("\u4e2d", 1024), ""},
		{"CJK over limit", strings.Repeat("\u4e2d", 1025), overLimit},
		{"emoji at limit", strings.Repeat("\U0001f600", 1024), ""},
		{"emoji over limit", strings.Repeat("\U0001f600", 1025), overLimit},
		{"600 accented", strings.Repeat("\u00e9", 600), ""},
		{"342 CJK", strings.Repeat("\u4e2d", 342), ""},
		{"mixed below limit", strings.Repeat("a", 709) + strings.Repeat("\u00e9", 158), ""},
		{"combining mark", strings.Repeat("a", 1022) + "e\u0301\u4e2d", overLimit},
		{"trailing space", strings.Repeat("a", 1024) + " ", overLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := ValidateSkillFull(&AgentSkill{Name: "test", Description: tc.description})
			if err := result.Error(); !result.Valid() || err != nil {
				t.Fatalf("expected valid skill, got errors %v and error %v", result.Errors, err)
			}
			if tc.wantWarning == "" {
				if len(result.Warnings) != 0 {
					t.Errorf("unexpected warnings: %v", result.Warnings)
				}
			} else if len(result.Warnings) != 1 || result.Warnings[0] != tc.wantWarning {
				t.Errorf("expected only %q, got %v", tc.wantWarning, result.Warnings)
			}
		})
	}
}

func TestValidateSkillFull_BodyTooManyLines(t *testing.T) {
	// Create body with 501 lines
	lines := make([]string, 501)
	for i := range lines {
		lines[i] = "line content"
	}
	skill := &AgentSkill{
		Name:        "test",
		Description: "Test",
		Body:        strings.Join(lines, "\n"),
	}

	result := ValidateSkillFull(skill)
	if !result.Valid() {
		t.Errorf("expected valid (warning only), got errors: %v", result.Errors)
	}
	if !containsSubstring(result.Warnings, "body exceeds") && !containsSubstring(result.Warnings, "lines") {
		t.Errorf("expected body lines warning, got warnings: %v", result.Warnings)
	}
}

func TestValidateSkillFull_BodyTooManyTokens(t *testing.T) {
	// 5001 * 4 = 20004 bytes -> ~5001 tokens
	skill := &AgentSkill{
		Name:        "test",
		Description: "Test",
		Body:        strings.Repeat("word", 5001),
	}

	result := ValidateSkillFull(skill)
	if !result.Valid() {
		t.Errorf("expected valid (warning only), got errors: %v", result.Errors)
	}
	if !containsSubstring(result.Warnings, "tokens") {
		t.Errorf("expected token warning, got warnings: %v", result.Warnings)
	}
}

func TestValidateSkillName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "valid simple", input: "test", wantErr: false},
		{name: "valid with hyphens", input: "my-cool-skill", wantErr: false},
		{name: "valid with numbers", input: "skill123", wantErr: false},
		{name: "valid single char", input: "a", wantErr: false},
		{name: "valid max length", input: strings.Repeat("a", 64), wantErr: false},
		{name: "empty", input: "", wantErr: true},
		{name: "uppercase", input: "MySkill", wantErr: true},
		{name: "spaces", input: "my skill", wantErr: true},
		{name: "underscores", input: "my_skill", wantErr: true},
		{name: "dots", input: "my.skill", wantErr: true},
		{name: "leading hyphen", input: "-skill", wantErr: true},
		{name: "trailing hyphen", input: "skill-", wantErr: true},
		{name: "consecutive hyphens", input: "my--skill", wantErr: true},
		{name: "too long", input: strings.Repeat("a", 65), wantErr: true},
		{name: "special chars", input: "skill@1", wantErr: true},
		{name: "path traversal", input: "../etc", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateSkillName(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateSkillName(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
		})
	}
}

func TestValidateSkillFull_MultipleErrors(t *testing.T) {
	skill := &AgentSkill{} // Missing both name and description

	result := ValidateSkillFull(skill)
	if result.Valid() {
		t.Error("expected invalid, got valid")
	}
	if len(result.Errors) < 2 {
		t.Errorf("expected at least 2 errors, got %d: %v", len(result.Errors), result.Errors)
	}
}

func TestValidationResult_Error(t *testing.T) {
	t.Run("no errors returns nil", func(t *testing.T) {
		result := &ValidationResult{Warnings: []string{"warning"}}
		if result.Error() != nil {
			t.Errorf("expected nil error, got %v", result.Error())
		}
	})

	t.Run("errors joined with semicolons", func(t *testing.T) {
		result := &ValidationResult{
			Errors: []string{"first error", "second error"},
		}
		err := result.Error()
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "first error") || !strings.Contains(err.Error(), "second error") {
			t.Errorf("error should contain all errors, got: %v", err)
		}
	})
}

// containsSubstring checks if any string in the slice contains the given substring.
func containsSubstring(strs []string, sub string) bool {
	for _, s := range strs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
