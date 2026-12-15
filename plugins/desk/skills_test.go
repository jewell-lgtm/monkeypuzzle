package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallDeskSkills(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for range 2 {
		cmd := skillCmd()
		cmd.SetArgs([]string{"install", "--user"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"mp-desk", "unstick"} {
		doc, err := os.ReadFile(filepath.Join(home, ".agents", "skills", name, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(doc), "---\nname: "+name+"\n") {
			t.Fatalf("wrong skill %s", name)
		}
		link, err := os.ReadFile(filepath.Join(home, ".claude", "skills", name, "SKILL.md"))
		if err != nil || string(doc) != string(link) {
			t.Fatalf("broken link for %s: %v", name, err)
		}
	}
}
