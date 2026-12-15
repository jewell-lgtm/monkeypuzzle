//go:build integration

package main_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHandover(t *testing.T) {
	e := setupTestEnv(t)
	defer e.cleanup()
	data := filepath.Join(e.tmpDir, "data")
	repo := projectTestRepo(t, e, data, filepath.Join(e.tmpDir, "repos"), "alpha")
	run := func(dir, stdin string, args ...string) map[string]any {
		t.Helper()
		cmd := exec.Command(e.binPath, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "MP_DATA_DIR="+data, "MP_CONFIG_DIR="+e.configDir)
		cmd.Stdin = strings.NewReader(stdin)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, stderr.String())
		}
		var got map[string]any
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if strings.Contains(string(out)+stderr.String(), "private notes") {
			t.Fatal("brief leaked into command output")
		}
		return got
	}
	const contents = "# Fix basket\n\nprivate notes\n"
	src := filepath.Join(e.tmpDir, "Save basket.md")
	if err := os.WriteFile(src, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	const def = ".DONOTCOMMIT/HANDOVER.md"
	if run(repo, "", "config", "get", "handover_path")["value"] != def {
		t.Fatal("wrong default")
	}
	check := func(got map[string]any, name, rel string) string {
		t.Helper()
		work := filepath.Join(repo, ".monkeypuzzle", "pieces", name)
		path := filepath.Join(work, rel)
		if got["name"] != name || got["handover_path"] != path {
			t.Fatalf("create: %v", got)
		}
		b, err := os.ReadFile(path)
		if err != nil || string(b) != contents {
			t.Fatalf("copy: %v %q", err, b)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal("handover should be private")
		}
		if err := exec.Command("git", "-C", work, "check-ignore", "-q", "--", rel).Run(); err != nil {
			t.Fatal("brief not ignored")
		}
		if run(filepath.Dir(path), "", "status", "--json")["handover_path"] != path {
			t.Fatal("status did not find handover from subdirectory")
		}
		return work
	}
	first := check(run(repo, "", "create", "--handover", src), "save-basket", def)
	custom := ".notes/brief.md"
	run(repo, "", "config", "set", "handover_path", custom)
	check(run(first, contents, "create", "--handover", "-"), "fix-basket", custom)
	check(run(repo, contents, "create", "--name", "override", "--handover", "-"), "override", custom)
	input, _ := json.Marshal(map[string]string{"name": "json-piece", "handover": src})
	check(run(repo, string(input), "create"), "json-piece", custom)
	inline, _ := json.Marshal(map[string]string{"name": "inline", "handover_markdown": contents})
	check(run(repo, string(inline), "create"), "inline", custom)
	plain := run(repo, "", "create", "--name", "plain")
	work := plain["worktree_path"].(string)
	if _, ok := run(work, "", "status", "--json")["handover_path"]; ok {
		t.Fatal("reported absent handover")
	}
	manual := filepath.Join(work, custom)
	if err := os.MkdirAll(filepath.Dir(manual), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manual, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if run(work, "", "status", "--json")["handover_path"] != manual {
		t.Fatal("missed manually placed brief")
	}
	if run(first, "", "status", "--json")["handover_path"] != filepath.Join(first, def) {
		t.Fatal("changed config lost original handover")
	}
	for _, bad := range []string{"../escape", "/absolute", ".git/config", "*.md", "x\n!other"} {
		if _, _, ok := mpRunAllowFail(t, e, repo, data, "config", "set", "handover_path", bad); ok {
			t.Fatalf("accepted %q", bad)
		}
	}
	for _, args := range [][]string{{"--handover", "-"}, {"--handover", src + ".missing"}, {"--handover", src, "--prompt", "no"}, {"--handover", src, "--remote", "box"}} {
		if _, _, ok := mpRunAllowFail(t, e, repo, data, append([]string{"create", "--name", "invalid"}, args...)...); ok {
			t.Fatalf("accepted %v", args)
		}
		if _, err := os.Stat(filepath.Join(repo, ".monkeypuzzle", "pieces", "invalid")); !os.IsNotExist(err) {
			t.Fatal("invalid input created a worktree")
		}
	}
}
