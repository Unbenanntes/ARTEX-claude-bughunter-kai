package agent

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"time"
)

// Refusal fallback (design doc 7.1). A reply that ends with stop_reason
// "refusal" (a safeguard stopped the turn) reaches the provider as turn error
// kind refusal; the sidecar has switched the CLI's own refusal fallback off,
// so the host decides. The provider moves that conversation to the refusal
// fallback model within the same profile and subscription: effort, thinking,
// tools and system prompt stay as the profile says, only the model changes,
// and the session is rebuilt from the host history like any other model change
// (the refused reply is never part of that history). This is not failover: no
// other profile, pool member or chain entry is involved, and the error stays
// pinned to the profile like every bridge error.
//
// The fallback is off unless ARTEX_CLAUDE_REFUSAL_FALLBACK is set: replaying a
// refused conversation on another model is a choice the operator makes for
// their own account, not a default. Off, a refused turn is the call's error
// (bridgeRefusalError, no model switch, nothing remembered for the key).

// claudeRefusalFallback is the model a refused conversation moves to.
const claudeRefusalFallback = "claude-opus-5"

// claudeRefusalFallbackEnv turns the refusal fallback on ("1", "true", "on" or
// "yes"). Read when a provider is built.
const claudeRefusalFallbackEnv = "ARTEX_CLAUDE_REFUSAL_FALLBACK"

func claudeRefusalFallbackEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(claudeRefusalFallbackEnv))) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

var bridgeModelDateSuffix = regexp.MustCompile(`-\d{8}$`)

// sameBridgeModel reports whether two model names select the same model as far
// as the refusal fallback is concerned. Case, surrounding space, the CLI's
// "[1m]" context marker and a release-date suffix do not count. Aliases are
// not resolved: "opus" and "claude-opus-5-5" are other models than
// claude-opus-5, so a session on either still switches to it.
func sameBridgeModel(a, b string) bool {
	key := func(m string) string {
		m = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(m)), "[1m]")
		return bridgeModelDateSuffix.ReplaceAllString(m, "")
	}
	return key(a) == key(b)
}

// bridgeDemotion is a session key that moved to the refusal fallback model.
// Every later call under the key runs on it: the options digest is computed
// from the model in use, so without this the next call would rebuild the
// conversation back onto the model that refused it. It lives in memory until
// the key's session is reaped as idle (a session-cap eviction keeps it: the
// key is likely to come back), and a process restart starts from the profile's
// model again.
type bridgeDemotion struct {
	from, to, category string
	last               time.Time // last call that ran on it; only for pruning
}

// IsTerminalClaudeRefusal reports whether err is a claude-oauth refusal that no
// retry layer should reissue. With the refusal fallback off, the same request
// on the same model and account would only be refused again, and repeated
// refusals are exactly what an operator protecting a subscription account
// wants to avoid; with it on, a retry is how the call reaches the fallback
// model, so it stays retryable. The text check covers errors that crossed a
// layer which kept only the message.
func IsTerminalClaudeRefusal(err error) bool {
	if err == nil || claudeRefusalFallbackEnabled() {
		return false
	}
	var re *bridgeRefusalError
	if errors.As(err, &re) {
		return true
	}
	return strings.Contains(err.Error(), "claude-oauth: refusal: ")
}

// bridgeRefusalError is a turn the model refused. Its text carries no HTTP
// status. With the fallback on, the task router's same-provider retry and the
// worker's model_error rerun reissue the call (both are bounded) and the
// reissued call runs on the fallback model; with it off, IsTerminalClaudeRefusal
// makes both layers give up at once. note says what
// the provider did about it.
type bridgeRefusalError struct {
	category string
	message  string
	note     string
}

func (e *bridgeRefusalError) Error() string {
	s := "claude-oauth: refusal: " + e.message
	if e.note != "" {
		s += " (" + e.note + ")"
	}
	return s
}

var bridgeRefusalCategory = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func newBridgeRefusalError(e *bridgeError) *bridgeRefusalError {
	cat := strings.TrimSpace(e.Category)
	if !bridgeRefusalCategory.MatchString(cat) {
		cat = ""
	}
	msg := scrubBridgeText(strings.TrimSpace(e.Message))
	if msg == "" {
		msg = "the model's safeguards stopped this turn"
	}
	return &bridgeRefusalError{category: cat, message: msg}
}

// callModel is the model a call runs on: the call's own switch (override, set
// once a refusal moved this call), else the key's demotion, else the profile's
// model.
func (p *claudeBridgeProvider) callModel(key, override string) string {
	if override != "" {
		return override
	}
	if key != "" {
		p.mu.Lock()
		defer p.mu.Unlock()
		if d, ok := p.demoted[key]; ok {
			d.last = time.Now()
			p.demoted[key] = d
			return d.to
		}
	}
	return p.model
}

// onRefusal decides where a refused turn leads. It returns the fallback model
// and the rebuild reason when the conversation moves to it, or "" when it does
// not: the feature is off (ARTEX_CLAUDE_REFUSAL_FALLBACK unset), the call already runs on the fallback model (so a
// refusal there is the call's error and never a loop), or the call has no
// session id and cannot be retried in place (a call without a key switches only
// itself, and only while it can still retry). A key remembers the switch for
// its later calls (stickiness), including when this call can no longer retry
// and returns the error for the upper layers to reissue.
func (p *claudeBridgeProvider) onRefusal(key, current string, re *bridgeRefusalError, inPlace bool) (to, why string) {
	target := claudeRefusalFallback
	switch {
	case !p.refusalFallback:
		re.note = "refusal fallback is off; " + claudeRefusalFallbackEnv + "=1 retries refused turns on " + target
		slog.Info("[claude-bridge] refusal", "key", key, "model", current, "category", re.category, "fallback", "off")
		return "", ""
	case sameBridgeModel(current, target):
		re.note = "already on the refusal fallback model " + target
		return "", ""
	case key == "" && !inPlace:
		re.note = "a call without a session id switches models only while it can retry in place"
		return "", ""
	}
	category := re.category
	if category == "" {
		category = "none given"
	}
	why = fmt.Sprintf("refusal fallback: the model refused a turn (category %s), moving from %s to %s", category, current, target)
	if key != "" {
		now := time.Now()
		p.mu.Lock()
		p.setDemotion(key, bridgeDemotion{from: current, to: target, category: re.category, last: now})
		// The refused session is already forgotten; the call that replaces it
		// (this one in place, or the upper layer's reissue) logs this reason.
		if g, ok := p.gone[key]; ok {
			g.why = why
			p.gone[key] = g
		}
		p.mu.Unlock()
		re.note = "the conversation continues on " + target
	}
	slog.Info("[claude-bridge] refusal fallback", "key", key, "from", current, "to", target, "category", re.category)
	return target, why
}

// setDemotion records a key's demotion. The map is pruned like the gone map:
// keys of finished runs are never called again, so past 256 entries the ones
// unused for longer than the idle timeout go. Called with p.mu held.
func (p *claudeBridgeProvider) setDemotion(key string, d bridgeDemotion) {
	if len(p.demoted) >= 256 {
		cutoff := time.Now().Add(-p.host.idle)
		for k, old := range p.demoted {
			if old.last.Before(cutoff) {
				delete(p.demoted, k)
			}
		}
	}
	p.demoted[key] = d
}
