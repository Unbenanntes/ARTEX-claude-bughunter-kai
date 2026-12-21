package server

import (
	"errors"
	"testing"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/norma/harness"
)

func TestClaudeRefusalIsNotRetriedWithFallbackOff(t *testing.T) {
	t.Setenv("ARTEX_CLAUDE_REFUSAL_FALLBACK", "")
	err := errors.New("claude-oauth: refusal: the model's safeguards stopped this turn (refusal fallback is off)")
	if isRetryableStreamError(err) {
		t.Error("same-provider retry must not reissue a refused call")
	}
	if retryableWorkerModelError(harness.ReasonModelError, err) {
		t.Error("model_error rerun must not reissue a refused call")
	}
	if !agent.IsTerminalClaudeRefusal(err) {
		t.Fatal("precondition: refusal text should be recognized")
	}

	t.Setenv("ARTEX_CLAUDE_REFUSAL_FALLBACK", "1")
	if !isRetryableStreamError(err) {
		t.Error("with the fallback on, the retry is how the call reaches the fallback model")
	}
}
