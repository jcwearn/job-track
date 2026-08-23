package store

import (
	"context"
	"errors"
	"time"

	"github.com/jcwearn/job-track/internal/track"
)

// EmailMessage is a message that has been read.
type EmailMessage struct {
	ID         string
	MessageID  string
	InReplyTo  string
	FromName   string
	FromEmail  string
	Subject    string
	Kind       string
	ReceivedAt *time.Time
	CreatedAt  time.Time
}

// RecordMessage inserts a message, or returns the existing row and false if it
// has already been read.
//
// The boolean is the whole point: it is what makes re-reading a mailbox a
// no-op instead of a duplicate run.
func (s *Store) RecordMessage(ctx context.Context, m EmailMessage) (EmailMessage, bool, error) {
	const q = `
		INSERT INTO email_message (message_id, in_reply_to, from_name, from_email, subject, kind, received_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (message_id) DO NOTHING
		RETURNING id, message_id, in_reply_to, from_name, from_email, subject, kind, received_at, created_at`

	var out EmailMessage
	err := s.pool.QueryRow(ctx, q, m.MessageID, m.InReplyTo, m.FromName, m.FromEmail,
		m.Subject, m.Kind, m.ReceivedAt).
		Scan(&out.ID, &out.MessageID, &out.InReplyTo, &out.FromName, &out.FromEmail,
			&out.Subject, &out.Kind, &out.ReceivedAt, &out.CreatedAt)

	if errors.Is(wrapErr(err), ErrNotFound) {
		// DO NOTHING returns no row, which is how a conflict reports itself.
		existing, getErr := s.messageByID(ctx, m.MessageID)
		return existing, false, getErr
	}
	if err != nil {
		return EmailMessage{}, false, wrapErr(err)
	}
	return out, true, nil
}

func (s *Store) messageByID(ctx context.Context, messageID string) (EmailMessage, error) {
	const q = `
		SELECT id, message_id, in_reply_to, from_name, from_email, subject, kind, received_at, created_at
		FROM email_message WHERE message_id = $1`

	var out EmailMessage
	err := s.pool.QueryRow(ctx, q, messageID).
		Scan(&out.ID, &out.MessageID, &out.InReplyTo, &out.FromName, &out.FromEmail,
			&out.Subject, &out.Kind, &out.ReceivedAt, &out.CreatedAt)
	return out, wrapErr(err)
}

// LinkMessage records that a message produced a lead. Linking the same pair
// twice is a no-op.
func (s *Store) LinkMessage(ctx context.Context, leadID, messageRowID string) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO lead_message (lead_id, email_message_id) VALUES ($1,$2)
		 ON CONFLICT DO NOTHING`, leadID, messageRowID)
	return wrapErr(err)
}

// MessagesForLead returns the messages that produced a lead, newest first.
func (s *Store) MessagesForLead(ctx context.Context, leadID string) ([]EmailMessage, error) {
	const q = `
		SELECT m.id, m.message_id, m.in_reply_to, m.from_name, m.from_email,
		       m.subject, m.kind, m.received_at, m.created_at
		FROM email_message m
		JOIN lead_message lm ON lm.email_message_id = m.id
		WHERE lm.lead_id = $1
		ORDER BY m.received_at DESC NULLS LAST, m.created_at DESC`

	rows, err := s.pool.Query(ctx, q, leadID)
	if err != nil {
		return nil, wrapErr(err)
	}
	defer rows.Close()

	var out []EmailMessage
	for rows.Next() {
		var m EmailMessage
		if err := rows.Scan(&m.ID, &m.MessageID, &m.InReplyTo, &m.FromName, &m.FromEmail,
			&m.Subject, &m.Kind, &m.ReceivedAt, &m.CreatedAt); err != nil {
			return nil, wrapErr(err)
		}
		out = append(out, m)
	}
	return out, wrapErr(rows.Err())
}

// MatchLead finds an existing lead for an incoming candidate.
//
// External identifier first, because it is the sender's own and survives the
// wording drifting between digests; company and title second, because two
// recruiters pitching the same role at the same company is one opportunity.
func (s *Store) MatchLead(ctx context.Context, externalID *string, company, title string) (track.Lead, error) {
	if externalID != nil && *externalID != "" {
		l, err := s.FindLeadByExternalID(ctx, *externalID)
		if err == nil {
			return l, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return track.Lead{}, err
		}
	}
	if l, err := s.FindLead(ctx, company, title); err == nil {
		return l, nil
	} else if !errors.Is(err, ErrNotFound) {
		return track.Lead{}, err
	}

	// A message that names a company but no role -- a recruiter following up,
	// an assessment invitation -- cannot match on title because it has none.
	// Matching on the company alone attaches it to what is already tracked
	// there, which is nearly always what it is about, rather than opening a
	// second lead for the same conversation.
	if title == "" {
		return s.findLeadByCompany(ctx, company)
	}
	return track.Lead{}, ErrNotFound
}

// findLeadByCompany returns the most recent lead at a company.
func (s *Store) findLeadByCompany(ctx context.Context, company string) (track.Lead, error) {
	return scanLead(s.pool.QueryRow(ctx,
		`SELECT`+leadColumns+leadFrom+
			` WHERE lower(l.company) = lower($1)`+
			` ORDER BY coalesce(l.received_at, l.created_at) DESC LIMIT 1`, company))
}
