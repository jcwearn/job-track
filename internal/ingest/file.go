package ingest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/mail"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/jcwearn/job-track/internal/store"
)

// File ingests a mail file.
//
// It accepts a single message, or a wrapper carrying many as message/rfc822
// attachments -- which is what forwarding a selection out of a mail client
// produces, and the only export format that needs no extra tooling to make.
func File(ctx context.Context, s *store.Store, path string, log *slog.Logger) (Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return Result{}, fmt.Errorf("open mail file: %w", err)
	}
	defer func() { _ = f.Close() }()

	in := NewIngester(s, log)

	outer, err := mail.ReadMessage(f)
	if err != nil {
		return Result{}, fmt.Errorf("read mail file: %w", err)
	}

	mediaType, params, err := mime.ParseMediaType(outer.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(mediaType, "multipart/") {
		// A single message. Re-open, because reading the headers consumed them.
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return Result{}, err
		}
		return in.One(ctx, f)
	}

	// Buffered and sorted rather than streamed, because order matters: a
	// follow-up that names a company but no role is matched against the leads
	// that already exist, so it has to be read after the message that created
	// them. Ingesting newest-first opens a second lead for the same
	// conversation. A mail export is a few megabytes; holding it is cheap.
	var messages [][]byte
	mr := multipart.NewReader(outer.Body, params["boundary"])
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Result{}, fmt.Errorf("read part: %w", err)
		}

		ct, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
		if ct != "message/rfc822" {
			continue
		}

		raw, err := io.ReadAll(part)
		if err != nil {
			return Result{}, fmt.Errorf("read part body: %w", err)
		}
		messages = append(messages, raw)
	}

	sortByDate(messages, log)

	var total Result
	for _, raw := range messages {
		res, err := in.One(ctx, bytes.NewReader(raw))
		if err != nil {
			// One unreadable message should not abandon the rest.
			log.Warn("skipping a message", "error", err)
			continue
		}
		total.Add(res)
	}

	return total, nil
}

// sortByDate orders messages oldest first. Anything undated sorts last, since
// it cannot be placed and should not displace a message that can.
func sortByDate(messages [][]byte, log *slog.Logger) {
	dates := make(map[int]time.Time, len(messages))
	for i, raw := range messages {
		m, err := Parse(bytes.NewReader(raw))
		if err != nil {
			log.Debug("undated message", "index", i, "error", err)
			continue
		}
		dates[i] = m.Date
	}

	idx := make([]int, len(messages))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		da, db := dates[idx[a]], dates[idx[b]]
		if da.IsZero() != db.IsZero() {
			return db.IsZero()
		}
		return da.Before(db)
	})

	sorted := make([][]byte, len(messages))
	for i, j := range idx {
		sorted[i] = messages[j]
	}
	copy(messages, sorted)
}
