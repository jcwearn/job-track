package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/jcwearn/job-track/internal/score"
	"github.com/jcwearn/job-track/internal/store"
	"github.com/jcwearn/job-track/internal/track"
)

// Result reports what ingesting produced.
type Result struct {
	MessagesRead    int
	MessagesSkipped int // already read on an earlier run
	LeadsCreated    int
	LeadsMatched    int // the message described a lead already tracked
	NotJobs         int
}

// Ingester writes parsed mail into the store.
type Ingester struct {
	store *store.Store
	log   *slog.Logger
}

// NewIngester builds one.
func NewIngester(s *store.Store, log *slog.Logger) *Ingester {
	if log == nil {
		log = slog.Default()
	}
	return &Ingester{store: s, log: log}
}

// One reads a single message and records whatever it describes.
//
// Idempotent on the RFC-822 Message-ID: a message already read is skipped
// whole, without re-parsing, so pointing this at the same mailbox twice costs
// one query per message and changes nothing.
func (in *Ingester) One(ctx context.Context, r io.Reader) (Result, error) {
	var res Result

	msg, err := Parse(r)
	if err != nil {
		return res, err
	}
	if msg.ID == "" {
		// Without a Message-ID there is no way to know whether this has been
		// seen. Refusing is better than importing duplicates on every run.
		return res, errors.New("message has no Message-ID")
	}

	kind := Classify(msg)

	rec := store.EmailMessage{
		MessageID: msg.ID,
		InReplyTo: msg.InReplyTo,
		FromName:  msg.From.Name,
		FromEmail: msg.From.Email,
		Subject:   msg.Subject,
		Kind:      string(kind),
	}
	if !msg.Date.IsZero() {
		d := msg.Date
		rec.ReceivedAt = &d
	}

	stored, fresh, err := in.store.RecordMessage(ctx, rec)
	if err != nil {
		return res, fmt.Errorf("record message: %w", err)
	}
	if !fresh {
		res.MessagesSkipped++
		return res, nil
	}
	res.MessagesRead++

	if kind == KindNotAJob {
		res.NotJobs++
		return res, nil
	}

	for _, c := range Extract(msg) {
		created, err := in.record(ctx, c, stored, msg)
		if err != nil {
			return res, err
		}
		if created {
			res.LeadsCreated++
		} else {
			res.LeadsMatched++
		}
	}

	return res, nil
}

// record stores one candidate, matching it against what is already tracked.
func (in *Ingester) record(ctx context.Context, c Candidate, msg store.EmailMessage, parsed Message) (bool, error) {
	var externalID *string
	if c.ExternalID != "" {
		id := c.ExternalID
		externalID = &id
	}

	existing, err := in.store.MatchLead(ctx, externalID, c.Lead.Company, c.Lead.Title)
	switch {
	case err == nil:
		// Already tracked. The lead itself is left exactly as it is -- it has
		// accumulated notes and a status that a second pitch must not undo --
		// and the arrival is recorded on its timeline instead.
		if err := in.store.LinkMessage(ctx, existing.ID, msg.ID); err != nil {
			return false, err
		}
		if _, err := in.store.AddActivity(ctx, track.Activity{
			LeadID:     existing.ID,
			Kind:       track.ActivityEmailReceived,
			Body:       activityBody(parsed),
			OccurredAt: parsed.Date,
		}); err != nil {
			return false, err
		}
		return false, nil

	case !errors.Is(err, store.ErrNotFound):
		return false, fmt.Errorf("match lead: %w", err)
	}

	lead := c.Lead
	lead.ExternalID = externalID
	lead.NeedsReview = c.NeedsReview

	// Graded on the way in, so a lead is never sitting on the board without
	// one. The criteria are read per message rather than cached, because a
	// long ingest can straddle someone editing them and the newer answer is
	// the better one.
	if criteria, err := in.store.Criteria(ctx); err == nil {
		res := score.Grade(lead, criteria)
		lead.Grade = res.Grade
		lead.GradeReasons = res.Reasons
	} else {
		in.log.Warn("could not read criteria; leaving the lead ungraded", "error", err)
	}

	if c.Contact != nil && c.Contact.Name != "" {
		contact, err := in.store.UpsertContact(ctx, *c.Contact)
		if err != nil {
			return false, fmt.Errorf("upsert contact: %w", err)
		}
		lead.ContactID = &contact.ID
	}

	created, err := in.store.CreateLead(ctx, lead)
	if err != nil {
		// Two candidates in one run can collide on company and title -- a
		// digest listing the same posting twice. Treat it the way a match is
		// treated rather than failing the whole message.
		if errors.Is(err, store.ErrDuplicate) {
			in.log.Debug("duplicate within one message", "company", lead.Company, "title", lead.Title)
			return false, nil
		}
		return false, fmt.Errorf("create lead %q: %w", lead.Company, err)
	}

	if err := in.store.LinkMessage(ctx, created.ID, msg.ID); err != nil {
		return false, err
	}
	if _, err := in.store.AddActivity(ctx, track.Activity{
		LeadID:     created.ID,
		Kind:       track.ActivityEmailReceived,
		Body:       activityBody(parsed),
		OccurredAt: parsed.Date,
	}); err != nil {
		return false, err
	}

	return true, nil
}

func activityBody(m Message) string {
	from := m.From.Name
	if from == "" {
		from = m.From.Email
	} else if m.From.Email != "" {
		from += " <" + m.From.Email + ">"
	}
	return from + "\n" + m.Subject
}

// Add sums two results, so a caller reading many messages can report one total.
func (r *Result) Add(other Result) {
	r.MessagesRead += other.MessagesRead
	r.MessagesSkipped += other.MessagesSkipped
	r.LeadsCreated += other.LeadsCreated
	r.LeadsMatched += other.LeadsMatched
	r.NotJobs += other.NotJobs
}
