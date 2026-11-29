package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Luolc/agent-fleet/internal/db"
)

func TestLocalSummariesRoundTrip(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	conn, err := db.Open("hist")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	thread := "C0TEST1234/1795000000.000100"
	if _, err := conn.Exec("INSERT INTO threads (thread, slug, channel, mapping, cwd, sessions, created_at) "+
		"VALUES (?1, ?2, 'C0TEST1234', 'x-repo-zilong', '/tmp', 2, 0)", thread, ThreadSlug(thread)); err != nil {
		t.Fatal(err)
	}
	if err := historyAbout("hist", thread, "x-repo-zilong", "黑五买什么"); err != nil {
		t.Fatal(err)
	}
	// A later title does not replace the first.
	if err := historyAbout("hist", thread, "x-repo-zilong", "something else"); err != nil {
		t.Fatal(err)
	}
	if err := keepLocalSummary(conn, "hist", thread, 1, "thread-x", "## Black Friday\n\nPicked the TV."); err != nil {
		t.Fatal(err)
	}
	if err := keepLocalSummary(conn, "hist", thread, 2, "thread-x", "Bought it."); err != nil {
		t.Fatal(err)
	}
	// A retried ending replaces its own summary.
	if err := keepLocalSummary(conn, "hist", thread, 2, "thread-x", "Bought it, 20% off."); err != nil {
		t.Fatal(err)
	}
	notes, err := localSummaries("hist", thread)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 3 {
		t.Fatalf("got %d notes, want 2 summaries and the pointer: %q", len(notes), notes)
	}
	if !strings.HasPrefix(notes[0], "# Session 1 ended") || !strings.Contains(notes[0], "Picked the TV.") {
		t.Errorf("first note = %q", notes[0])
	}
	if !strings.Contains(notes[1], "20% off") || strings.Contains(notes[1], "Bought it.\n") {
		t.Errorf("second note = %q", notes[1])
	}
	if !strings.Contains(notes[2], "fednet client read-thread "+thread) || !strings.Contains(notes[2], "INDEX.md") {
		t.Errorf("pointer = %q", notes[2])
	}
	root, _ := historyRoot("hist")
	index, err := os.ReadFile(filepath.Join(root, "INDEX.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := "· x-repo-zilong · 黑五买什么 · " + ThreadSlug(thread) + "/ (2)"
	if !strings.Contains(string(index), want) {
		t.Errorf("INDEX.md lacks %q:\n%s", want, index)
	}
	info, err := os.Stat(filepath.Join(root, ThreadSlug(thread), "session-001.md"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("session file mode: %v %v", info, err)
	}
}

func TestLocalSummariesNoneKept(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	notes, err := localSummaries("hist", "C0TEST1234/1795000000.000200")
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "No summary was kept") {
		t.Errorf("notes = %q", notes)
	}
}

func TestSummaryTitleFallsBackForAnOldThread(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	conn, err := db.Open("hist")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	thread := "C0TEST1234/1795000000.000300"
	if err := keepLocalSummary(conn, "hist", thread, 3, "thread-y", "\n# Trip to Hawaii\n\nBooked."); err != nil {
		t.Fatal(err)
	}
	root, _ := historyRoot("hist")
	about, err := os.ReadFile(filepath.Join(root, ThreadSlug(thread), "about"))
	if err != nil || !strings.Contains(string(about), "title: Trip to Hawaii\n") {
		t.Errorf("about = %q, %v", about, err)
	}
}
