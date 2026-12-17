package bundle

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// spec: harness-compilation/a-brace-glob-keeps-its-commas
func TestLoadRuleSplitsGlobsAtTopLevelCommas(t *testing.T) {
	cases := []struct {
		name  string
		globs string // the frontmatter value, quoted as the author wrote it
		want  []string
	}{
		{"brace glob beside a plain glob", `"src/**/*.{ts,tsx}, docs/**/*.md"`, []string{"src/**/*.{ts,tsx}", "docs/**/*.md"}},
		{"nested braces", `"{src,test/{unit,e2e}}/**,*.go"`, []string{"{src,test/{unit,e2e}}/**", "*.go"}},
		{"whitespace around a comma inside braces", `"*.{ts , tsx}, *.go"`, []string{"*.{ts,tsx}", "*.go"}},
		{"plain globs still split", `"*.ts,*.go"`, []string{"*.ts", "*.go"}},
		{"empty entries are dropped", `" ,*.ts,, *.go, "`, []string{"*.ts", "*.go"}},
		{"unquoted globs through the lenient parser", `*.{ts,tsx},*.go`, []string{"*.{ts,tsx}", "*.go"}},
		{"unclosed brace splits at every comma", `"src/{a,b,*.go"`, []string{"src/{a", "b", "*.go"}},
		{"stray closing brace splits at every comma", `"a},b,{c,d}"`, []string{"a}", "b", "{c", "d}"}},
		{"closing brace before its opening brace", `"}a,b{"`, []string{"}a", "b{"}},
		{"braces that close before they open", `"a}{,b"`, []string{"a}{", "b"}},
	}
	for _, tc := range cases {
		src := fstest.MapFS{"rules/review.mdc": {Data: []byte("---\nglobs: " + tc.globs + "\n---\n# Review\n")}}
		rule, err := LoadRule(src, "rules/review.mdc")
		if err != nil {
			t.Errorf("%s: LoadRule: %v", tc.name, err)
			continue
		}
		if !slices.Equal(rule.Globs, tc.want) {
			t.Errorf("%s: globs = %q, want %q", tc.name, rule.Globs, tc.want)
		}
		if rule.Body != "# Review\n" {
			t.Errorf("%s: body = %q", tc.name, rule.Body)
		}

		// Cursor and Windsurf output joins the patterns with commas. Joining
		// must give what splitting at every comma gives, so regrouping the
		// patterns never changes those bytes.
		var everyComma []string
		for part := range strings.SplitSeq(strings.Trim(tc.globs, `"`), ",") {
			if part = strings.TrimSpace(part); part != "" {
				everyComma = append(everyComma, part)
			}
		}
		if got, want := strings.Join(rule.Globs, ","), strings.Join(everyComma, ","); got != want {
			t.Errorf("%s: comma-joined globs = %q, want %q", tc.name, got, want)
		}
	}

	src := fstest.MapFS{"rules/review.mdc": {Data: []byte("---\nglobs:\n  - \"*.{ts, tsx}\"\n  - \"a,b\"\n---\n# Review\n")}}
	rule, err := LoadRule(src, "rules/review.mdc")
	if err != nil {
		t.Fatalf("list globs: LoadRule: %v", err)
	}
	if want := []string{"*.{ts, tsx}", "a,b"}; !slices.Equal(rule.Globs, want) {
		t.Errorf("list globs = %q, want each entry unchanged %q", rule.Globs, want)
	}
}
