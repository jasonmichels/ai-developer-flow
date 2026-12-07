package model

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestClarificationPrompts(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		{"saved numbered assessment",
			"I understand the intended outcome.\n\n**Blocking questions**\n\n1. **Who should we optimize installation for?** Identify the priority entry point.\n2. **Who should the revised docs serve?**\n   Describe what they should do after reading.\n\n**Nonblocking suggestion**\n\n3. Use the existing setup commands.",
			[]string{"Who should we optimize installation for? Identify the priority entry point.", "Who should the revised docs serve? Describe what they should do after reading."}},
		{"bullet requests", "Clarification questions:\n- Specify the supported systems.\n* Does this include existing users?", []string{"Specify the supported systems.", "Does this include existing users?"}},
		{"plain stakeholder draft", "The threshold is $100. Is loyalty in scope?", []string{"The threshold is $100. Is loyalty in scope?"}},
		{"prose questions", "Review summary.\n\nWhat should change?\nWho will use it?", []string{"What should change?", "Who will use it?"}},
		{"unstructured request", "Please confirm which version you use.", []string{"Please confirm which version you use."}},
		{"suggestions only", "## Optional suggestions\n- Use the existing setup", []string{"What would you like to clarify about these requirements?"}},
		{"missing draft", "", []string{"What would you like to clarify about these requirements?"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := (Requirements{Questions: tt.text}).ClarificationPrompts()
			if !slices.Equal(got, tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStructuredClarificationsAndLegacyHashInput(t *testing.T) {
	const legacy = `{"gate":"HOLD","outcome":"","items":null,"simplifications":null,"questions":"Which platform?","markdown":""}`
	var r Requirements
	if err := json.Unmarshal([]byte(legacy), &r); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(r)
	if err != nil || string(encoded) != legacy {
		t.Fatalf("previously saved review changed on serialization: %s, %v", encoded, err)
	}
	r.BlockingQuestions = []string{" ", "  Which __setup__?  ", "Is `__init__` supported?"}
	if got := r.ClarificationPrompts(); !slices.Equal(got, []string{"Which setup?", "Is __init__ supported?"}) {
		t.Fatalf("structured questions: %q", got)
	}
	r.BlockingQuestions = []string{"\t"}
	if got := r.ClarificationPrompts(); !slices.Equal(got, []string{"Which platform?"}) {
		t.Fatalf("legacy fallback: %q", got)
	}
}
