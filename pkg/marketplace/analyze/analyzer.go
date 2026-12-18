package analyze

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"unicode/utf8"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// FileSet is a set of supporting files keyed by relative path.
type FileSet map[string][]byte

// Report is the result of analyzing a resource and its supporting files.
type Report struct {
	Findings []Finding
	Rejected bool
}

// Analyzer analyzes a resource for security and policy findings.
type Analyzer interface {
	Name() string
	Analyze(ctx context.Context, r ir.Resource, files FileSet, opts Options) (Report, error)
}

// analyzerName returns the analyzer name to use for findings.
func analyzerName(opts Options, fallback string) string {
	if opts.Analyzer != "" {
		return opts.Analyzer
	}
	if fallback != "" {
		return fallback
	}
	return "marketplace.analyze"
}

// applyPolicy sets Severity and PolicyOutcome on each finding and returns true
// if any finding triggers a reject outcome.
func applyPolicy(findings []Finding, policy Policy) ([]Finding, bool) {
	rejected := false
	for i := range findings {
		outcome := policy.OutcomeFor(findings[i].Code)
		findings[i].PolicyOutcome = outcome
		switch outcome {
		case OutcomeReject:
			findings[i].Severity = OutcomeReject
			rejected = true
		case OutcomeWarn:
			findings[i].Severity = OutcomeWarn
		default:
			findings[i].Severity = "info"
		}
	}
	return findings, rejected
}

// truncateFindings enforces MaxFindings while never discarding a reject
// finding. It keeps all reject findings, then fills the remaining budget with
// warn and info findings in their original stable order.
func truncateFindings(findings []Finding, max int) []Finding {
	if max <= 0 || len(findings) <= max {
		return findings
	}

	var reject, warn, info []Finding
	for _, f := range findings {
		switch f.Severity {
		case OutcomeReject:
			reject = append(reject, f)
		case OutcomeWarn:
			warn = append(warn, f)
		default:
			info = append(info, f)
		}
	}

	// Reject findings are never dropped, even if that exceeds MaxFindings.
	if len(reject) >= max {
		slog.Debug("truncated findings: kept all reject findings", "kept", len(reject), "max", max)
		return reject
	}

	result := make([]Finding, 0, max)
	result = append(result, reject...)
	remaining := max - len(reject)

	n := len(warn)
	if n > remaining {
		n = remaining
	}
	if n > 0 {
		result = append(result, warn[:n]...)
		remaining -= n
	}

	n = len(info)
	if n > remaining {
		n = remaining
	}
	if n > 0 {
		result = append(result, info[:n]...)
	}

	slog.Debug("truncated findings", "kept", len(result), "dropped", len(findings)-len(result), "max", max)
	return result
}

// baseAnalyze extracts textual fields from r and the supplied files, runs the
// shared scanners and asset scanner, and applies policy outcomes. It is the
// common analysis stage used by all per-kind analyzers.
func baseAnalyze(ctx context.Context, r ir.Resource, files FileSet, name string, opts Options) (Report, error) {
	return baseAnalyzeSamples(ctx, extractResourceSamples(r), files, name, opts)
}

// baseAnalyzeSamples is the common scanner pipeline with an explicit resource
// sample set. Some resource fields, notably MCP credentials, must never be
// scanned into persisted finding messages; those analyzers provide only their
// intentionally public samples here.
func baseAnalyzeSamples(ctx context.Context, samples []textSample, files FileSet, name string, opts Options) (Report, error) {
	if ctx.Err() != nil {
		return Report{}, ctx.Err()
	}

	an := analyzerName(opts, name)

	if err := checkLimits(files, opts.Limits); err != nil {
		return Report{}, err
	}

	paths := slices.Sorted(maps.Keys(files))
	for _, path := range paths {
		data := files[path]
		if len(data) == 0 {
			continue
		}
		samples = append(samples, textSample{path: path, content: string(data), isFile: true})
	}

	var findings []Finding
	for _, s := range samples {
		if s.isFile && !utf8.ValidString(s.content) {
			if !isRecognizedBinary([]byte(s.content)) {
				findings = append(findings, NewFinding(FindingInvalidUTF8,
					"support file is not valid UTF-8 and has no recognized binary signature",
					an, &SourceRange{File: s.path}))
			}
			continue
		}
		findings = append(findings, runSharedScanners(s.content, s.path, an)...)
	}

	findings = append(findings, scanAssets(files, paths, an)...)

	findings, rejected := applyPolicy(findings, opts.Policy)
	if opts.Limits.MaxFindings > 0 {
		findings = truncateFindings(findings, opts.Limits.MaxFindings)
	}

	return Report{Findings: findings, Rejected: rejected}, nil
}

// textSample is a unit of content that scanners inspect.
type textSample struct {
	path    string
	content string
	isFile  bool
}

func checkLimits(files FileSet, limits Limits) error {
	if limits.MaxFiles > 0 && len(files) > limits.MaxFiles {
		return fmt.Errorf("file set exceeds MaxFiles limit %d", limits.MaxFiles)
	}
	var total int64
	for _, data := range files {
		sz := int64(len(data))
		if limits.MaxFileBytes > 0 && sz > limits.MaxFileBytes {
			return fmt.Errorf("file exceeds MaxFileBytes limit %d", limits.MaxFileBytes)
		}
		total += sz
		if limits.MaxTotalBytes > 0 && total > limits.MaxTotalBytes {
			return fmt.Errorf("file set exceeds MaxTotalBytes limit %d", limits.MaxTotalBytes)
		}
	}
	return nil
}

// isRecognizedBinary exempts known binary signatures, never filenames or the
// generic octet-stream fallback. It does not attest structural validity.
func isRecognizedBinary(data []byte) bool {
	switch http.DetectContentType(data) {
	case "image/x-icon", "image/bmp", "image/gif", "image/webp", "image/png", "image/jpeg",
		"application/vnd.ms-fontobject", "font/ttf", "font/otf", "font/collection", "font/woff", "font/woff2",
		"audio/aiff", "audio/mpeg", "application/ogg", "audio/midi", "video/avi", "audio/wave", "video/mp4", "video/webm",
		"application/pdf", "application/x-gzip", "application/zip", "application/x-rar-compressed":
		return true
	default:
		return false
	}
}
