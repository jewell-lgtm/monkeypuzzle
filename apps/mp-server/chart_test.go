package main

import (
	"os/exec"
	"strings"
	"testing"
)

const chartDir = "../../deploy/charts/monkeypuzzle"

func renderChart(t *testing.T, args ...string) string {
	t.Helper()
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm not installed")
	}
	base := []string{"template", "mp", chartDir, "-f", chartDir + "/ci/test-values.yaml",
		"--show-only", "templates/server-deployment.yaml"}
	out, err := exec.Command(helm, append(base, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	return string(out)
}

func TestChart_Analytics(t *testing.T) {
	if out := renderChart(t); strings.Contains(out, "ANALYTICS_") {
		t.Fatalf("analytics env rendered by default:\n%s", out)
	}

	out := renderChart(t,
		"--set", "analytics.scriptURL=https://analytics.example.com/script.js",
		"--set", "analytics.websiteID=self-hosted-site")
	for _, want := range []string{
		"- name: ANALYTICS_SCRIPT_URL\n              value: \"https://analytics.example.com/script.js\"",
		"- name: ANALYTICS_WEBSITE_ID\n              value: \"self-hosted-site\"",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("server deployment missing %q:\n%s", want, out)
		}
	}
}
