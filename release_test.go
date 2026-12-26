package openstreamer

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// releaseRepo is a repository to run scripts/release.sh in.
type releaseRepo struct {
	t      *testing.T
	dir    string
	script string
}

func newReleaseRepo(t *testing.T) *releaseRepo {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the script runs in CI, on Linux")
	}
	script, err := filepath.Abs("scripts/release.sh")
	if err != nil {
		t.Fatal(err)
	}
	r := &releaseRepo{t: t, dir: t.TempDir(), script: script}
	r.git("init", "-q", "-b", "main")
	r.write("go.mod", "module example.com/sdk\n")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "first")
	r.git("branch", "release")
	return r
}

func (r *releaseRepo) write(name, text string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *releaseRepo) run(name string, args ...string) (string, error) {
	cmd := exec.CommandContext(context.Background(), name, args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "RELEASE_DIR="+r.dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r *releaseRepo) git(args ...string) {
	r.t.Helper()
	if out, err := r.run("git", args...); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// bump commits a version and its notes on main.
func (r *releaseRepo) bump(version, changelog string) {
	r.t.Helper()
	r.git("checkout", "-q", "main")
	r.write("version.go", "package x\n\nconst (\n\tVersion = \""+version+"\"\n\tServerVersion = \"v2.0.3\"\n)\n")
	r.write("CHANGELOG.md", changelog)
	r.git("add", "-A")
	r.git("commit", "-q", "-m", version)
	r.git("update-ref", "refs/remotes/origin/main", "main")
	r.git("checkout", "-q", "release")
}

func (r *releaseRepo) merge() {
	r.t.Helper()
	r.git("merge", "-q", "--no-ff", "-m", "release", "main")
}

// check runs the guards. want is the tag, or a part of the refusal.
func (r *releaseRepo) check(want string) {
	r.t.Helper()
	out, err := r.run("sh", r.script, "check")
	if tag := strings.HasPrefix(want, "tag="); tag != (err == nil) || (tag && out != want+"\n") || !strings.Contains(out, want) {
		r.t.Errorf("got %q, %v; want %q", out, err, want)
	}
}

const notesOf1 = "# Changelog\n\nIntro.\n\n## v0.1.0\n\n- One.\n\n- Two.\n"

func TestReleaseGuards(t *testing.T) {
	r := newReleaseRepo(t)
	r.bump("v0.1.0", notesOf1)
	r.merge()
	r.check("tag=v0.1.0")
	r.git("tag", "v0.1.0")
	r.check("tag=v0.1.0") // a second run of the same release

	r.bump("v0.1.0", "# Changelog\n\n## v0.1.0\n\n- Changed.\n")
	r.merge()
	r.check("v0.1.0 is released already")

	r.bump("v0.0.9", "## v0.0.9\n\n- Old.\n")
	r.merge()
	r.check("v0.0.9 is older than v0.1.0")

	r.bump("v0.10.0", "## v0.10.0\n\n## v0.1.0\n\n- One.\n")
	r.merge()
	r.check(`no section "## v0.10.0"`)

	r.bump("v0.10", "## v0.10\n\n- X.\n")
	r.merge()
	r.check("want vMAJOR.MINOR.PATCH")

	r.bump("v2.0.0", "## v2.0.0\n\n- X.\n")
	r.merge()
	r.check("needs the module path to end in /v2")

	r.bump("v0.10.0", "## v0.10.0\n\n- X.\n")
	r.merge()
	r.check("tag=v0.10.0")
}

func TestReleaseComesFromMain(t *testing.T) {
	r := newReleaseRepo(t)
	r.bump("v0.1.0", notesOf1)
	r.git("merge", "-q", "--squash", "main")
	r.git("commit", "-q", "-m", "squashed")
	r.check("does not come from main")

	r = newReleaseRepo(t)
	r.write("extra", "x")
	r.git("checkout", "-q", "release")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "on release")
	r.bump("v0.1.0", notesOf1)
	r.merge()
	r.check("release holds changes that main lacks")
}

func TestReleaseNotes(t *testing.T) {
	r := newReleaseRepo(t)
	r.bump("v0.1.0", notesOf1+"\n## v0.0.1\n\n- Zero.\n")
	r.merge()
	if out, err := r.run("sh", r.script, "notes"); err != nil || strings.TrimSpace(out) != "- One.\n\n- Two." {
		t.Errorf("got %q, %v", out, err)
	}
	out, err := exec.CommandContext(context.Background(), "sh", "scripts/release.sh", "notes").CombinedOutput()
	if err != nil || !strings.HasPrefix(string(out), "Made for Open Streamer "+ServerVersion) {
		t.Errorf("this repository's notes: %q, %v", out, err)
	}
}
