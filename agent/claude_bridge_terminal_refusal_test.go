package agent

import (
	"errors"
	"fmt"
	"testing"
)

func TestIsTerminalClaudeRefusal(t *testing.T) {
	refused := &bridgeRefusalError{message: "the model's safeguards stopped this turn"}
	wrapped := fmt.Errorf("worker run: %w", refused)
	flattened := errors.New("stream: " + refused.Error())

	t.Setenv(claudeRefusalFallbackEnv, "")
	for name, err := range map[string]error{"direct": refused, "wrapped": wrapped, "text only": flattened} {
		if !IsTerminalClaudeRefusal(err) {
			t.Errorf("%s: fallback off, want terminal", name)
		}
	}
	for name, err := range map[string]error{"nil": nil, "other": errors.New("status 529 overloaded")} {
		if IsTerminalClaudeRefusal(err) {
			t.Errorf("%s: want not terminal", name)
		}
	}

	t.Setenv(claudeRefusalFallbackEnv, "1")
	if IsTerminalClaudeRefusal(refused) {
		t.Error("fallback on: a refusal must stay retryable so the retry reaches the fallback model")
	}
}
