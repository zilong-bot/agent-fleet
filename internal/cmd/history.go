// Local thread history, for a scope without a Linear team: each session's
// summary is kept on this machine, given to the thread's next session as
// the thread ticket's summaries are with Linear, and listed in an index the
// agents can search for earlier threads on the same subject.
//
//	<state>/fleet/<scope>-threads/
//	    INDEX.md                 one line per thread, newest first
//	    <thread slug>/about      title, channel, thread key, first seen
//	    <thread slug>/session-001.md, session-002.md, ...

package cmd

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Luolc/agent-fleet/internal/db"
	"github.com/Luolc/agent-fleet/internal/exit"
)

// historyRoot is the scope's local thread history directory.
func historyRoot(scope string) (string, error) {
	path, err := db.Path(scope)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(path, ".db") + "-threads", nil
}

// historyDir is one thread's directory in the scope's history.
func historyDir(scope, thread string) (string, error) {
	root, err := historyRoot(scope)
	return filepath.Join(root, ThreadSlug(thread)), err
}

// writeAtomic writes `body` to `path` through a temporary file beside it.
func writeAtomic(path string, body []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".")
	if err != nil {
		return exit.IO(err)
	}
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return exit.IO(err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return exit.IO(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return exit.IO(err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return exit.IO(err)
	}
	return nil
}

// historyAbout records a thread's title (its first message, as a ticket
// title is made) and where it is, once: an existing `about` is kept.
func historyAbout(scope, thread, channel, title string) error {
	dir, err := historyDir(scope, thread)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return exit.IO(err)
	}
	path := filepath.Join(dir, "about")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if title = strings.TrimSpace(title); title == "" {
		title = "Thread " + thread
	}
	body := fmt.Sprintf("title: %s\nchannel: %s\nthread: %s\nfirst: %s\n",
		oneLine(title), channel, thread, time.Now().Format("2006-01-02"))
	return writeAtomic(path, []byte(body))
}

// oneLine is `text` on one line, at most 120 characters.
func oneLine(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 120 {
		text = string(r[:119]) + "…"
	}
	return text
}

// keepLocalSummary writes the summary of `session` of `thread` (agent
// `agent`) to the scope's history, then rewrites the index. A summary
// written again (a retried ending) replaces the first.
func keepLocalSummary(conn querier, scope, thread string, session int64, agent, summary string) error {
	row, err := threadByKey(conn, thread)
	if err != nil {
		return err
	}
	channel := ""
	if row != nil {
		channel = row.Mapping
	}
	title := summaryTitle(summary)
	if err := historyAbout(scope, thread, channel, title); err != nil {
		return err
	}
	dir, err := historyDir(scope, thread)
	if err != nil {
		return err
	}
	header := fmt.Sprintf("# Session %d ended %s\n\n", session, time.Now().Format("2006-01-02 15:04 MST"))
	if path := transcriptOf(conn, agent); path != "" {
		header += "Transcript: " + path + "\n\n"
	}
	body := header + strings.TrimSpace(summary) + "\n"
	if err := writeAtomic(filepath.Join(dir, fmt.Sprintf("session-%03d.md", session)), []byte(body)); err != nil {
		return err
	}
	return writeHistoryIndex(scope)
}

// summaryTitle is the first non-empty line of `text`, without Markdown
// heading marks.
func summaryTitle(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#")); line != "" {
			return line
		}
	}
	return ""
}

// transcriptOf is the transcript the ledger recorded for the agent's
// newest row, empty when none was.
func transcriptOf(conn querier, agent string) string {
	var path string
	err := conn.QueryRow("SELECT t.path FROM transcripts t JOIN agents a ON a.id = t.agent WHERE a.name = ?1 "+
		"ORDER BY a.id DESC, t.rowid DESC LIMIT 1", agent).Scan(&path)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ""
	}
	return path
}

// localSummaries are the thread's kept summaries, oldest first, and a
// last note on where to read more.
func localSummaries(scope, thread string) ([]string, error) {
	dir, err := historyDir(scope, thread)
	if err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(dir, "session-*.md"))
	if err != nil {
		return nil, exit.IO(err)
	}
	sort.Strings(files)
	var notes []string
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			return nil, exit.IO(err)
		}
		notes = append(notes, strings.TrimSpace(string(body)))
	}
	root, _ := historyRoot(scope)
	more := fmt.Sprintf("The whole conversation: `fednet client read-thread %s`; each summary above names its session's "+
		"transcript.", thread)
	if len(notes) == 0 {
		more = "No summary was kept of the earlier sessions. " + more
	}
	return append(notes, more+fmt.Sprintf(" Your other past threads: %s/INDEX.md.", root)), nil
}

// historyEntry is one thread in the index.
type historyEntry struct {
	slug, title, channel, last string
	sessions                   int
}

// readHistoryEntry is a thread directory's line in the index: its `about`
// and its summaries' count and newest date.
func readHistoryEntry(dir string) historyEntry {
	e := historyEntry{slug: filepath.Base(dir)}
	about, _ := os.ReadFile(filepath.Join(dir, "about"))
	for _, line := range strings.Split(string(about), "\n") {
		k, v, _ := strings.Cut(line, ": ")
		switch k {
		case "title":
			e.title = v
		case "channel":
			e.channel = v
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "session-*.md"))
	e.sessions = len(files)
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			continue
		}
		if t := info.ModTime().Format("2006-01-02"); t > e.last {
			e.last = t
		}
	}
	return e
}

// writeHistoryIndex rewrites INDEX.md from the thread directories: newest
// summary first.
func writeHistoryIndex(scope string) error {
	root, err := historyRoot(scope)
	if err != nil {
		return err
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return exit.IO(err)
	}
	var entries []historyEntry
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		if e := readHistoryEntry(filepath.Join(root, d.Name())); e.sessions > 0 {
			entries = append(entries, e)
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].last != entries[j].last {
			return entries[i].last > entries[j].last
		}
		return entries[i].slug < entries[j].slug
	})
	var b strings.Builder
	b.WriteString("# Past threads of this bot\n\nNewest first: last summary · channel · title · directory (sessions).\n" +
		"Written by fleet at every session's end; read a thread's session-*.md for what was done.\n\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "- %s · %s · %s · %s/ (%d)\n", e.last, e.channel, e.title, e.slug, e.sessions)
	}
	return writeAtomic(filepath.Join(root, "INDEX.md"), []byte(b.String()))
}
