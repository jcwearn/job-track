package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jcwearn/job-track/internal/track"
)

// leadColumns is the select list, and the order scanLead reads in. The two are
// a pair: change one and the other stops compiling into nonsense rather than
// failing loudly, so they live next to each other.
const leadColumns = `
	l.id, l.company, l.title, l.status, l.work_mode, l.city,
	l.comp_min, l.comp_max, l.tech_stack, l.source, l.source_detail,
	l.url, l.notes, l.grade, l.grade_reasons, l.contact_id,
	l.external_id, l.needs_review, l.received_at, l.created_at, l.updated_at,
	c.id, c.name, c.email, c.org, c.role_title, c.phone,
	c.linkedin_url, c.is_agency, c.notes`

const leadFrom = ` FROM lead l LEFT JOIN contact c ON c.id = l.contact_id`

// scanLead reads one joined lead+contact row.
func scanLead(row pgx.Row) (track.Lead, error) {
	var (
		l          track.Lead
		compMin    *int32
		compMax    *int32
		contactID  *string
		externalID *string
		receivedAt *time.Time

		cID       *string
		cName     *string
		cEmail    *string
		cOrg      *string
		cRole     *string
		cPhone    *string
		cLinkedIn *string
		cAgency   *bool
		cNotes    *string
	)

	err := row.Scan(
		&l.ID, &l.Company, &l.Title, &l.Status, &l.WorkMode, &l.City,
		&compMin, &compMax, &l.TechStack, &l.Source, &l.SourceDetail,
		&l.URL, &l.Notes, &l.Grade, &l.GradeReasons, &contactID,
		&externalID, &l.NeedsReview, &receivedAt, &l.CreatedAt, &l.UpdatedAt,
		&cID, &cName, &cEmail, &cOrg, &cRole, &cPhone,
		&cLinkedIn, &cAgency, &cNotes,
	)
	if err != nil {
		return track.Lead{}, wrapErr(err)
	}

	// comp_min/comp_max are integer in Postgres and int in Go; the pointer
	// round-trip through int32 is what keeps "not stated" distinct from zero.
	if compMin != nil {
		v := int(*compMin)
		l.CompMin = &v
	}
	if compMax != nil {
		v := int(*compMax)
		l.CompMax = &v
	}
	l.ContactID = contactID
	l.ExternalID = externalID
	l.ReceivedAt = receivedAt

	if cID != nil {
		l.Contact = &track.Contact{
			ID: *cID, Name: deref(cName), Email: deref(cEmail), Org: deref(cOrg),
			RoleTitle: deref(cRole), Phone: deref(cPhone), LinkedInURL: deref(cLinkedIn),
			IsAgency: cAgency != nil && *cAgency, Notes: deref(cNotes),
		}
	}
	return l, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// CreateLead inserts a lead and returns it with its generated ID.
func (s *Store) CreateLead(ctx context.Context, l track.Lead) (track.Lead, error) {
	const q = `
		INSERT INTO lead (company, title, status, work_mode, city, comp_min, comp_max,
		                  tech_stack, source, source_detail, url, notes, grade,
		                  grade_reasons, contact_id, received_at, external_id, needs_review)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		RETURNING id`

	l.Status = defaultStatus(l.Status)
	l.WorkMode = defaultMode(l.WorkMode)
	l.Source = defaultSource(l.Source)

	var id string
	err := s.pool.QueryRow(ctx, q,
		l.Company, l.Title, l.Status, l.WorkMode, l.City, l.CompMin, l.CompMax,
		nonNilSlice(l.TechStack), l.Source, l.SourceDetail, l.URL, l.Notes, l.Grade,
		nonNilSlice(l.GradeReasons), l.ContactID, l.ReceivedAt, l.ExternalID, l.NeedsReview,
	).Scan(&id)
	if err != nil {
		return track.Lead{}, wrapErr(err)
	}
	return s.GetLead(ctx, id)
}

// GetLead returns one lead by ID.
func (s *Store) GetLead(ctx context.Context, id string) (track.Lead, error) {
	return scanLead(s.pool.QueryRow(ctx, `SELECT`+leadColumns+leadFrom+` WHERE l.id = $1`, id))
}

// UpdateLead overwrites every editable field.
//
// This is a whole-record write rather than a patch because the only writer is a
// form that submits every field, and a partial update API would be three times
// the code for a caller that does not exist.
func (s *Store) UpdateLead(ctx context.Context, l track.Lead) (track.Lead, error) {
	const q = `
		UPDATE lead SET
			company = $2, title = $3, status = $4, work_mode = $5, city = $6,
			comp_min = $7, comp_max = $8, tech_stack = $9, source = $10,
			source_detail = $11, url = $12, notes = $13, grade = $14,
			grade_reasons = $15, contact_id = $16, received_at = $17,
			external_id = $18, needs_review = $19, updated_at = now()
		WHERE id = $1
		RETURNING id`

	l.Status = defaultStatus(l.Status)
	l.WorkMode = defaultMode(l.WorkMode)
	l.Source = defaultSource(l.Source)

	var id string
	err := s.pool.QueryRow(ctx, q,
		l.ID, l.Company, l.Title, l.Status, l.WorkMode, l.City, l.CompMin, l.CompMax,
		nonNilSlice(l.TechStack), l.Source, l.SourceDetail, l.URL, l.Notes, l.Grade,
		nonNilSlice(l.GradeReasons), l.ContactID, l.ReceivedAt, l.ExternalID, l.NeedsReview,
	).Scan(&id)
	if err != nil {
		return track.Lead{}, wrapErr(err)
	}
	return s.GetLead(ctx, id)
}

// SetStatus moves a lead and records the move on its timeline in one
// transaction.
//
// The activity row is the point. A status that changed with no trace of when or
// from what is the thing that makes a months-long search unauditable, and
// leaving it to the caller means it eventually gets forgotten at one call site.
func (s *Store) SetStatus(ctx context.Context, id string, to track.Status) (track.Lead, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return track.Lead{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Read the current status under a row lock before overwriting it. Reading
	// it back out of the UPDATE's RETURNING clause would be one statement
	// instead of two, but a subquery there resolves against the statement's own
	// snapshot, so what it reports the row changed *from* is not something to
	// rely on.
	var from track.Status
	if err := tx.QueryRow(ctx,
		`SELECT status FROM lead WHERE id = $1 FOR UPDATE`, id,
	).Scan(&from); err != nil {
		return track.Lead{}, wrapErr(err)
	}

	if _, err := tx.Exec(ctx,
		`UPDATE lead SET status = $2, updated_at = now() WHERE id = $1`, id, to,
	); err != nil {
		return track.Lead{}, wrapErr(err)
	}

	if from != to {
		body := fmt.Sprintf("%s → %s", from.Label(), to.Label())
		if _, err := tx.Exec(ctx,
			`INSERT INTO activity (lead_id, kind, body) VALUES ($1, $2, $3)`,
			id, track.ActivityStatusChange, body,
		); err != nil {
			return track.Lead{}, wrapErr(err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return track.Lead{}, err
	}
	return s.GetLead(ctx, id)
}

// DeleteLead removes a lead and, by cascade, its timeline and tasks.
func (s *Store) DeleteLead(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM lead WHERE id = $1`, id)
	if err != nil {
		return wrapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// LeadFilter narrows a list query. The zero value lists every non-terminal
// lead, newest first.
type LeadFilter struct {
	Status          track.Status
	WorkMode        track.WorkMode
	Source          track.Source
	Grade           string
	Search          string
	IncludeTerminal bool
}

// ListLeads returns leads matching the filter, newest first by when they
// arrived.
func (s *Store) ListLeads(ctx context.Context, f LeadFilter) ([]track.Lead, error) {
	var (
		where []string
		args  []any
	)
	add := func(clause string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(clause, len(args)))
	}

	if f.Status != "" {
		add("l.status = $%d", string(f.Status))
	} else if !f.IncludeTerminal {
		where = append(where, "l.status NOT IN ('rejected','declined','archived')")
	}
	if f.WorkMode != "" {
		add("l.work_mode = $%d", string(f.WorkMode))
	}
	if f.Source != "" {
		add("l.source = $%d", string(f.Source))
	}
	if f.Grade != "" {
		add("l.grade = $%d", f.Grade)
	}
	if q := strings.TrimSpace(f.Search); q != "" {
		// ILIKE over the four fields worth searching. This is a single-user
		// tracker holding a few hundred rows at most; full-text indexing would
		// be machinery in service of a query that is already instant.
		add("(l.company ILIKE $%[1]d OR l.title ILIKE $%[1]d OR l.notes ILIKE $%[1]d "+
			"OR array_to_string(l.tech_stack, ' ') ILIKE $%[1]d)", "%"+q+"%")
	}

	sql := `SELECT` + leadColumns + leadFrom
	if len(where) > 0 {
		sql += " WHERE " + strings.Join(where, " AND ")
	}
	sql += ` ORDER BY coalesce(l.received_at, l.created_at) DESC, l.company`

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, wrapErr(err)
	}
	defer rows.Close()

	var out []track.Lead
	for rows.Next() {
		l, err := scanLead(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, wrapErr(rows.Err())
}

// Board groups the active leads into their pipeline columns.
//
// Terminal statuses are excluded: a board with a Rejected column that only ever
// grows is a board you stop reading.
func (s *Store) Board(ctx context.Context) (map[track.Status][]track.Lead, error) {
	leads, err := s.ListLeads(ctx, LeadFilter{})
	if err != nil {
		return nil, err
	}
	board := make(map[track.Status][]track.Lead, len(track.ActiveStatuses()))
	for _, l := range leads {
		board[l.Status] = append(board[l.Status], l)
	}
	return board, nil
}

// CountsByStatus returns how many leads sit in each status, terminal included.
func (s *Store) CountsByStatus(ctx context.Context) (map[track.Status]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT status, count(*) FROM lead GROUP BY status`)
	if err != nil {
		return nil, wrapErr(err)
	}
	defer rows.Close()

	out := make(map[track.Status]int)
	for rows.Next() {
		var st track.Status
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, wrapErr(err)
		}
		out[st] = n
	}
	return out, wrapErr(rows.Err())
}

func defaultStatus(s track.Status) track.Status {
	if !s.Valid() {
		return track.StatusNew
	}
	return s
}

func defaultMode(m track.WorkMode) track.WorkMode {
	if !m.Valid() {
		return track.ModeUnknown
	}
	return m
}

func defaultSource(s track.Source) track.Source {
	if !s.Valid() {
		return track.SourceManual
	}
	return s
}

// nonNilSlice keeps a nil Go slice from becoming a NULL array, which the NOT
// NULL columns would reject.
func nonNilSlice(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// FindLead looks a lead up the way the unique index does: by company and
// title, case-insensitively.
//
// The seed importer uses it to decide whether a lead is new *before* touching
// contacts. Creating the contact first and letting CreateLead fail on the
// unique index would leave a fresh row behind on every re-import for any
// contact with no email address -- those cannot be collapsed by the partial
// unique index, so they accumulate.
func (s *Store) FindLead(ctx context.Context, company, title string) (track.Lead, error) {
	return scanLead(s.pool.QueryRow(ctx,
		`SELECT`+leadColumns+leadFrom+
			` WHERE lower(l.company) = lower($1) AND lower(l.title) = lower($2)`,
		company, title))
}

// FindLeadByExternalID looks a lead up by the sending platform's own posting
// identifier.
func (s *Store) FindLeadByExternalID(ctx context.Context, externalID string) (track.Lead, error) {
	return scanLead(s.pool.QueryRow(ctx,
		`SELECT`+leadColumns+leadFrom+` WHERE l.external_id = $1`, externalID))
}
