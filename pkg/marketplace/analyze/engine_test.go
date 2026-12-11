package analyze

func hasFinding(findings []Finding, code, outcome string) bool {
	for _, finding := range findings {
		if finding.Code == code && finding.PolicyOutcome == outcome {
			return true
		}
	}
	return false
}
