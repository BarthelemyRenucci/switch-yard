// Package index brings the store up to date with the transcripts.
package index

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/repo"
	"github.com/BarthelemyRenucci/switch-yard/internal/store"
	"github.com/BarthelemyRenucci/switch-yard/internal/transcript"
)

// Sessions are stored in batches, because each write waits for the disk. An
// interruption loses one batch at most.
const (
	batchSize = 50
	batchTime = 200 * time.Millisecond
)

// Result counts what an update did.
type Result struct {
	Total   int // sessions that have a transcript
	Updated int
	Lines   int // unreadable lines, in all the parts that were read
}

type file struct {
	id   string
	path string
	info os.FileInfo
}

type outcome struct {
	session store.Session
	changed bool
	lines   int
	err     error
}

// Update reads what the transcripts under projects gained since the last time.
// A session whose transcript has disappeared stays in the index. A transcript
// that cannot be read does not prevent the others from being indexed.
func Update(ctx context.Context, s *store.Store, projects string) (Result, error) {
	files, problems, err := list(projects)
	if err != nil {
		return Result{}, err
	}
	states, err := s.States(ctx)
	if err != nil {
		return Result{}, err
	}
	result := Result{Total: len(files)}

	reading, stop := context.WithCancel(ctx)
	defer stop()
	work, outcomes := make(chan file), make(chan outcome)
	var workers sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), 8) {
		workers.Go(func() {
			for f := range work {
				outcomes <- read(reading, s, f, states[f.id])
			}
		})
	}
	go func() {
		defer close(outcomes)
		defer workers.Wait()
		defer close(work)
		for _, f := range files {
			select {
			case work <- f:
			case <-reading.Done():
				return
			}
		}
	}()

	var batch []store.Session
	var failure error // of the store: there is no point in going on
	last := time.Now()
	flush := func() {
		if len(batch) > 0 && failure == nil {
			var n int
			n, failure = s.Put(ctx, batch...)
			result.Updated += n
			if failure != nil {
				stop()
			}
		}
		batch, last = nil, time.Now()
	}
	for o := range outcomes {
		result.Lines += o.lines
		if o.err != nil {
			problems = append(problems, o.err)
		}
		if o.changed {
			batch = append(batch, o.session)
		}
		if len(batch) >= batchSize || time.Since(last) > batchTime {
			flush()
		}
	}
	flush()
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	return result, errors.Join(append(problems, failure)...)
}

// list returns one transcript per session. If there are several, the last one
// written is the one in use; the choice does not depend on the previous update.
func list(projects string) (files []file, problems []error, err error) {
	paths, err := filepath.Glob(filepath.Join(escape(projects), "*", "*.jsonl"))
	if err != nil {
		return nil, nil, fmt.Errorf("list transcripts: %w", err)
	}
	if len(paths) == 0 { // Glob hides errors
		if _, err := os.ReadDir(projects); err != nil && !os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("list transcripts: %w", err)
		}
	}
	position := map[string]int{}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			problems = append(problems, fmt.Errorf("read transcript: %w", err))
			continue
		}
		f := file{strings.TrimSuffix(filepath.Base(path), ".jsonl"), path, info}
		i, known := position[f.id]
		if !known {
			position[f.id] = len(files)
			files = append(files, f)
		} else if other := files[i].info; cmp.Or(info.ModTime().Compare(other.ModTime()), cmp.Compare(info.Size(), other.Size())) > 0 {
			files[i] = f
		}
	}
	return files, problems, nil
}

// read completes what is known of a session with the new lines of its transcript.
func read(ctx context.Context, s *store.Store, f file, state store.State) (o outcome) {
	var inode uint64
	if stat, ok := f.info.Sys().(*syscall.Stat_t); ok {
		inode = stat.Ino
	}
	// Another file, or one that shrank, is not the continuation of the old one.
	var facts transcript.Facts
	resume := state.Path == f.path && state.Inode == inode && f.info.Size() >= state.Read && state.Parser == transcript.Version
	if resume {
		if f.info.Size() == state.Read {
			return outcome{}
		}
		var err error
		facts, err = s.Facts(ctx, f.id)
		resume = err == nil // otherwise start again
	}
	if !resume {
		state.Read = 0
	}
	if ctx.Err() != nil {
		return outcome{}
	}

	in, err := os.Open(f.path)
	if err != nil {
		return outcome{err: fmt.Errorf("read transcript: %w", err)}
	}
	defer in.Close()
	if _, err := in.Seek(state.Read, io.SeekStart); err != nil {
		return outcome{err: fmt.Errorf("read transcript: %w", err)}
	}
	more, n, err := transcript.Scan(in)
	if err != nil {
		return outcome{err: err}
	}
	if n == 0 {
		return outcome{} // nothing but a line that is still being written
	}
	facts.Merge(more)
	name := ""
	if facts.CWD != "" {
		name = repo.Name(facts.CWD)
	}
	state.Path, state.Inode, state.Parser = f.path, inode, transcript.Version
	state.Read += n
	return outcome{store.Session{ID: f.id, State: state, Repo: name, Facts: facts}, true, more.Unreadable, nil}
}

// escape protects the characters that have a meaning in filepath.Glob.
func escape(path string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(path)
}
