package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Luolc/agent-fleet/internal/config"
	"github.com/Luolc/agent-fleet/internal/db"
)

func TestThreadSlugIsStableShortAndSafe(t *testing.T) {
	for key, want := range map[string]string{
		"C0123/1700000000.123": "c0123-1700000000-123",
		"D0ABC/1.1":            "d0abc-1-1",
		"///":                  "x",
	} {
		if got := ThreadSlug(key); got != want {
			t.Errorf("ThreadSlug(%q) = %q, want %q", key, got, want)
		}
	}
	long := "C0ABCDEFGHIJ/1700000000.123456"
	got := ThreadSlug(long)
	if len("thread-"+got) > 32 || got != ThreadSlug(long) || !strings.HasPrefix(got, "c0abcdefghij-170") {
		t.Errorf("ThreadSlug(%q) = %q", long, got)
	}
	if ThreadSlug(long) == ThreadSlug("C0ABCDEFGHIJ/1700000000.123457") {
		t.Error("two long keys share a slug")
	}
	if err := CheckAgentName("thread-" + got); err != nil {
		t.Error(err)
	}
}

func TestWithoutLeadingMentionsDropsOnlyTheMentionsAtTheStart(t *testing.T) {
	for text, want := range map[string]string{
		"<@UEXAMPLEBOT> import the A table":                  "import the A table",
		"<@UEXAMPLEBOT> <@W0ABC|bot>  import <@UEXAMPLEBOT>": "import <@UEXAMPLEBOT>",
		"  <@UEXAMPLEBOT>\nimport the A table":               "import the A table",
		"import <@UEXAMPLEBOT> the A table":                  "import <@UEXAMPLEBOT> the A table",
		"<@UEXAMPLEBOT>":                                     "",
		"plain":                                              "plain",
	} {
		if got := WithoutLeadingMentions(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestThreadKeyOfTakesAKeyOrASlackLink(t *testing.T) {
	for in, want := range map[string]string{
		"C0B/1700000009.000100": "C0B/1700000009.000100",
		"https://ws.example.test/archives/C0B/p1700000020000200?thread_ts=1700000009.000100&cid=C0B": "C0B/1700000009.000100",
		"https://ws.example.test/archives/C0B/p1700000009000100":                                     "C0B/1700000009.000100",
	} {
		if got, ok := ThreadKeyOf(in); got != want || !ok {
			t.Errorf("ThreadKeyOf(%q) = %q, %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"repo-x",
		"C0B",
		"https://ws.example.test/archives/C0B",
		"https://ws.example.test/archives/p1700000009000100",
		"https://ws.example.test/archives/C0B/1700000009000100",
		"https://ws.example.test/archives/C0B/p17000x0009000100",
		"https://ws.example.test/archives/C0B/p1700000009000100?thread_ts=soon",
		"https://ws.example.test/team/C0B/p1700000009000100",
	} {
		if got, ok := ThreadKeyOf(in); ok {
			t.Errorf("ThreadKeyOf(%q) = %q, want none", in, got)
		}
	}
}

func TestDMMappingResolutionOrderAndPaths(t *testing.T) {
	sc, err := config.ParseScope([]byte(`{"dm_users": {"U01EXAMPLE": "alice"}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		label, user, userName, want string
	}{
		{"dm_users wins over user_name", "U01EXAMPLE", "other-name", "dm-alice"},
		{"user_name sanitized when unmapped", "U02EXAMPLE", "Bob.Smith_01", "dm-bob-smith-01"},
		{"user sanitized when user_name empty", "U02EXAMPLE", "", "dm-u02example"},
		{"user sanitized when user_name non-ascii", "U02EXAMPLE", "---!!!---", "dm-u02example"},
		{"general fallback when both empty", "", "", "x-repo-general"},
		{"general fallback when both non-alphanumeric", "!!!", "___", "x-repo-general"},
	}
	for _, c := range cases {
		if got := ChannelMapping(sc, "", true, c.user, c.userName); got != c.want {
			t.Errorf("%s: got %q, want %q", c.label, got, c.want)
		}
	}
	if got := MappingDir(sc, "dm-alice"); got != "/home/u/x-repo/dm-alice" {
		t.Errorf("MappingDir(dm-alice) = %q", got)
	}
	if got := mappingScratch(sc, "dm-alice"); got != "/home/u/scratch/dm-alice" {
		t.Errorf("mappingScratch(dm-alice) = %q", got)
	}
	if got := crossRepoRoot(sc, "dm-alice"); got != "/home/u/x-repo/dm-alice" {
		t.Errorf("crossRepoRoot(dm-alice) = %q", got)
	}
	if got := crossRepoMapping(sc, "/home/u/x-repo/dm-alice"); got != "dm-alice" {
		t.Errorf("crossRepoMapping(dm-alice) = %q", got)
	}
	if got := crossRepoMapping(sc, "/home/u/x-repo/example-init"); got != "x-repo-example-init" {
		t.Errorf("crossRepoMapping(example-init) = %q", got)
	}
	if got := jobScratch(sc, "", "/home/u/x-repo/dm-alice/job-1"); got != "/home/u/scratch/dm-alice" {
		t.Errorf("jobScratch(dm-alice) = %q", got)
	}
	if got := jobMapping(sc, "dm-alice", "/home/u/x-repo/dm-alice"); got != "dm-alice" {
		t.Errorf("jobMapping(dm-alice) = %q", got)
	}
}

func TestJobAndWatchChannelResolution(t *testing.T) {
	conn, err := db.OpenAt(filepath.Join(t.TempDir(), "main.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	sc, err := config.ParseScope([]byte(`{}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"INSERT INTO threads (thread, slug, channel, mapping, cwd, created_at) VALUES ('C1/1.0', 'c1', 'C1', 'x-repo-example', '/home/u/x-repo/example', 1)",
		"INSERT INTO threads (thread, slug, channel, mapping, cwd, created_at) VALUES ('C2/1.0', 'c2', 'C2', 'repo-example', '/home/u/dev/example', 1)",
		"INSERT INTO threads (thread, slug, channel, mapping, cwd, created_at) VALUES ('D1/1.0', 'd1', 'D1', 'dm-alice', '/home/u/x-repo/dm-alice', 1)",
		"INSERT INTO jobs (job, repo, lead_cwd, home_thread, state, started_at) VALUES ('j-init', 'example', '/home/u/dev/example', 'C1/1.0', 'open', 1)",
		"INSERT INTO jobs (job, repo, lead_cwd, home_thread, state, started_at) VALUES ('j-dm', '', '/home/u/x-repo/dm-alice/j-dm', 'D1/1.0', 'open', 1)",
		"INSERT INTO jobs (job, repo, lead_cwd, home_thread, state, started_at) VALUES ('j-headless', 'example', '/home/u/dev/example', '', 'open', 1)",
		"INSERT INTO agents (name, role, thread, state, started_at) VALUES ('thread-d1', 'thread', 'D1/1.0', 'active', 1)",
		"INSERT INTO agents (name, role, job, state, started_at) VALUES ('j-init-lead', 'lead', 'j-init', 'active', 1)",
	} {
		if _, err := conn.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		label, thread, repo, leadCwd, want string
	}{
		{"single-repo from initiative thread", "C1/1.0", "example", "/home/u/dev/example", "x-repo-example"},
		{"single-repo from repo thread", "C2/1.0", "example", "/home/u/dev/example", "repo-example"},
		{"cross-repo from dm thread", "D1/1.0", "", "/home/u/x-repo/dm-alice/j-dm", "dm-alice"},
		{"headless single-repo", "", "example", "/home/u/dev/example", "repo-example"},
		{"headless initiative repo", "", "x-repo-example", "/home/u/x-repo/example", "x-repo-example"},
		{"headless dm repo", "", "dm-alice", "/home/u/x-repo/dm-alice", "dm-alice"},
		{"headless repo-prefixed", "", "repo-example", "/home/u/dev/repo-example", "repo-example"},
		{"cross-repo unrecorded dm dir", "", "", "/home/u/x-repo/dm-alice/j", "dm-alice"},
		{"cross-repo unrecorded init dir", "", "", "/home/u/x-repo/general/j", "x-repo-general"},
	} {
		if got, err := jobChannel(conn, sc, c.thread, c.repo, c.leadCwd); err != nil || got != c.want {
			t.Errorf("%s: got %q (%v), want %q", c.label, got, err, c.want)
		}
	}
	w := testWorkers(conn, sc)
	for _, c := range []struct {
		label string
		row   stopRow
		want  string
	}{
		{"stopped thread agent", stopRow{Role: "thread", Thread: "D1/1.0"}, "dm-alice"},
		{"stopped job worker", stopRow{Role: "worker", Job: "j-init"}, "x-repo-example"},
		{"stopped headless job lead", stopRow{Role: "lead", Job: "j-headless"}, "repo-example"},
		{"stopped agent with no job", stopRow{Role: "worker"}, ""},
	} {
		if got, err := w.stopChannel(c.row); err != nil || got != c.want {
			t.Errorf("stopChannel %s: got %q (%v), want %q", c.label, got, err, c.want)
		}
	}
	for _, c := range []struct {
		label string
		sub   subject
		want  string
	}{
		{"subject thread", subject{Thread: "C1/1.0"}, "x-repo-example"},
		{"subject job", subject{Job: "j-dm"}, "dm-alice"},
		{"subject headless job", subject{Job: "j-headless"}, "repo-example"},
		{"subject thread agent", subject{Agent: "thread-d1"}, "dm-alice"},
		{"subject job agent", subject{Agent: "j-init-lead"}, "x-repo-example"},
		{"scope-wide subject", subject{Key: "nightly"}, ""},
	} {
		if got, err := w.subjectChannel(c.sub); err != nil || got != c.want {
			t.Errorf("subjectChannel %s: got %q (%v), want %q", c.label, got, err, c.want)
		}
	}
}
