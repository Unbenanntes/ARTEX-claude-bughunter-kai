package report

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

// hostile is a single-line field a model or a target controls: it tries an
// image beacon, raw HTML, a link and a line break that starts a new heading.
const hostile = "x ![b](http://evil.example/p.png) <img src=x onerror=alert(1)> [c](javascript:alert(1)) `code`\n# Injected heading"

func assertInert(t *testing.T, where, md string) {
	t.Helper()
	for _, bad := range []string{"![b](", "[c](", "\n# Injected", " `code`"} {
		if strings.Contains(md, bad) {
			t.Errorf("%s: unescaped %q in\n%s", where, bad, md)
		}
	}
	if strings.Count(md, "<img") != strings.Count(md, `\<img`) {
		t.Errorf("%s: unescaped <img in\n%s", where, md)
	}
}

func TestMarkdownEscapesSingleLineFields(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{"name": hostile, "severity": "high <b>", "summary": "plain summary"})
	md := Markdown(Input{
		Title:    hostile,
		Goal:     hostile,
		Findings: []*db.Node{{ID: 1, Payload: payload}},
		Quality: map[int64]db.FindingQuality{1: {
			VerificationStatus: hostile, VerificationNote: hostile,
		}},
		Coverage: &db.CoverageLedger{Gaps: []db.CoverageGap{{Kind: "k", RiskArea: hostile, Vector: "v<i>"}}},
	})
	assertInert(t, "task report", md)
	if !strings.Contains(md, `x \!\[b\](http://evil.example/p.png) \<img src=x onerror=alert(1)\> \[c\](javascript:alert(1)) \`+"`code\\`"+` # Injected heading`) {
		t.Errorf("escaped title not found in\n%s", md)
	}
	if !strings.Contains(md, "[HIGH \\<B\\>] x ") {
		t.Errorf("severity not escaped in heading:\n%s", md)
	}
	if !strings.Contains(md, "[vector=v\\<i\\>]") {
		t.Errorf("gap vector not escaped:\n%s", md)
	}
}

func TestFindingsMarkdownEscapesSingleLineFields(t *testing.T) {
	f := &db.DBFinding{
		ID: 3, Name: hostile, VulnClass: hostile, Severity: "high", Status: hostile, ReportState: hostile,
		TaskDescription: hostile, VerificationNote: hostile, CreatedAt: time.Unix(1, 0),
		TrafficBindings: []db.FindingTrafficBinding{{
			ID: 9, Role: hostile, Note: hostile,
			Snapshot: db.TrafficEvidenceSnapshot{Method: "GE`T", URL: "http://t.example/`a`\n# x", Status: 200},
		}},
	}
	for name, md := range map[string]string{
		"summary export": FindingsMarkdown([]*db.DBFinding{f}, time.Unix(0, 0)),
		"single export":  SingleFindingMarkdown(f, time.Unix(0, 0)),
	} {
		assertInert(t, name, md)
		if !strings.Contains(md, "`GE%60T http://t.example/%60a%60 # x`") {
			t.Errorf("%s: traffic line not kept in its code span:\n%s", name, md)
		}
	}
}

// A body the reporter wrote whose title repeats the finding heading is still
// folded when the name has Markdown punctuation.
func TestReportBodyFoldsTitleWithPunctuation(t *testing.T) {
	name := "SQLi in /api/items?id=[n]"
	body := "# [HIGH] " + name + "\n\n## Overview\n\nbody"
	if got := reportBody(body, name, "high"); got != "## Overview\n\nbody" {
		t.Errorf("reportBody = %q", got)
	}
}

func TestCSVCellFormulaVariants(t *testing.T) {
	for in, want := range map[string]string{
		"\n=1+1":        "'\n=1+1",
		"\t=1+1":        "'\t=1+1",
		"  =1+1":        "'  =1+1",
		"\u3000=1+1":    "'\u3000=1+1",
		"＝HYPERLINK(1)": "'＝HYPERLINK(1)",
		"＋1":            "'＋1",
		"－1":            "'－1",
		"＠SUM(1)":       "'＠SUM(1)",
		"plain":         "plain",
		"  plain":       "  plain",
		"":              "",
		"   ":           "   ",
		"a=b":           "a=b",
		"日本語":           "日本語",
	} {
		if got := csvCell(in); got != want {
			t.Errorf("csvCell(%q) = %q, want %q", in, got, want)
		}
	}
	out := FindingsCSV([]*db.DBFinding{{ID: 1, Name: "\n=cmd|' /C calc'!A0", Summary: " ＝1", CreatedAt: time.Unix(0, 0)}})
	records, err := csv.NewReader(bytes.NewReader(out[3:])).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if row := records[1]; !strings.HasPrefix(row[1], "'") || !strings.HasPrefix(row[8], "'") {
		t.Errorf("formula cells not neutralized: %q", row)
	}
}
