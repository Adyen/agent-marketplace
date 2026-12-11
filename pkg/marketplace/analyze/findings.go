package analyze

import (
	"fmt"
)

// NewFinding builds a Finding with source range and analyzer metadata.
func NewFinding(code, message, analyzer string, sr *SourceRange) Finding {
	return Finding{
		Code:            code,
		Message:         message,
		Analyzer:        analyzer,
		AnalyzerVersion: AnalyzerVersionV1,
		SourceRange:     sr,
	}
}

// SourceRangeAt returns a source range for a byte offset inside content.
func SourceRangeAt(file, content string, offset int) *SourceRange {
	cursor := sourceRangeCursor{content: content}
	return cursor.at(file, offset)
}

// truncate returns a short, safely printable preview of s.
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// describeBytes returns a human-readable size description.
func describeBytes(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d bytes", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
}
