package store

import (
	"context"
	"strings"

	"github.com/jcwearn/job-track/internal/track"
)

const contactColumns = `
	id, name, email, org, role_title, phone, linkedin_url, is_agency, notes,
	created_at, updated_at`

// UpsertContact inserts a contact, or updates the existing one with the same
// email address.
//
// Upsert rather than insert because recruiters run sequences: the same person
// arrives four times over three weeks, sometimes from a different address shape
// and sometimes with a different phone number in the signature. Keying on the
// email address collapses those into one person without asking the user to
// notice.
func (s *Store) UpsertContact(ctx context.Context, c track.Contact) (track.Contact, error) {
	// A contact with no email has nothing to collapse on, so it is a plain
	// insert -- the partial unique index does not cover it either.
	if strings.TrimSpace(c.Email) == "" {
		const q = `
			INSERT INTO contact (name, email, org, role_title, phone, linkedin_url, is_agency, notes)
			VALUES ($1,'',$2,$3,$4,$5,$6,$7)
			RETURNING` + contactColumns
		return scanContact(s.pool.QueryRow(ctx, q,
			c.Name, c.Org, c.RoleTitle, c.Phone, c.LinkedInURL, c.IsAgency, c.Notes))
	}

	const q = `
		INSERT INTO contact (name, email, org, role_title, phone, linkedin_url, is_agency, notes)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (lower(email)) WHERE email <> '' DO UPDATE SET
			-- coalesce-to-existing on every optional field: a later, thinner
			-- message from the same person must not blank out details an
			-- earlier one carried.
			name         = CASE WHEN excluded.name <> '' THEN excluded.name ELSE contact.name END,
			org          = CASE WHEN excluded.org <> '' THEN excluded.org ELSE contact.org END,
			role_title   = CASE WHEN excluded.role_title <> '' THEN excluded.role_title ELSE contact.role_title END,
			phone        = CASE WHEN excluded.phone <> '' THEN excluded.phone ELSE contact.phone END,
			linkedin_url = CASE WHEN excluded.linkedin_url <> '' THEN excluded.linkedin_url ELSE contact.linkedin_url END,
			is_agency    = excluded.is_agency OR contact.is_agency,
			notes        = CASE WHEN excluded.notes <> '' THEN excluded.notes ELSE contact.notes END,
			updated_at   = now()
		RETURNING` + contactColumns

	return scanContact(s.pool.QueryRow(ctx, q,
		c.Name, c.Email, c.Org, c.RoleTitle, c.Phone, c.LinkedInURL, c.IsAgency, c.Notes))
}

// GetContact returns one contact by ID.
func (s *Store) GetContact(ctx context.Context, id string) (track.Contact, error) {
	return scanContact(s.pool.QueryRow(ctx,
		`SELECT`+contactColumns+` FROM contact WHERE id = $1`, id))
}

// ListContacts returns every contact, alphabetically.
func (s *Store) ListContacts(ctx context.Context) ([]track.Contact, error) {
	rows, err := s.pool.Query(ctx, `SELECT`+contactColumns+` FROM contact ORDER BY name`)
	if err != nil {
		return nil, wrapErr(err)
	}
	defer rows.Close()

	var out []track.Contact
	for rows.Next() {
		c, err := scanContact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, wrapErr(rows.Err())
}

type scanner interface{ Scan(dest ...any) error }

func scanContact(row scanner) (track.Contact, error) {
	var c track.Contact
	err := row.Scan(&c.ID, &c.Name, &c.Email, &c.Org, &c.RoleTitle, &c.Phone,
		&c.LinkedInURL, &c.IsAgency, &c.Notes, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return track.Contact{}, wrapErr(err)
	}
	return c, nil
}
