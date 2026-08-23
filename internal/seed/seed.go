// Package seed applies a config file: search criteria, plus any leads and
// tasks to start from.
//
// It exists so a setup can be reproduced from one file rather than retyped
// through a form -- on a fresh database, on a second machine, after a schema
// change. Applying it more than once is safe.
//
// The two halves have deliberately different semantics. Criteria are declared:
// the file says what they are and applying it makes them so, because there is
// one row and the file is the statement of intent. Leads and tasks are
// imported: anything already tracked is left exactly as it is, because those
// accumulate edits that a re-import must not undo.
//
// See config.example.json for the shape.
package seed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/jcwearn/job-track/internal/store"
	"github.com/jcwearn/job-track/internal/track"
)

// File is the on-disk shape.
//
// Comment exists only so a hand-edited file can carry a note to its reader. The
// decoder rejects unknown fields -- a typo should fail loudly rather than
// import a lead with a silently dropped salary -- which would otherwise make
// an explanatory key at the top of the file an error.
type File struct {
	Comment  string    `json:"_comment,omitempty"`
	Criteria *Criteria `json:"criteria,omitempty"`
	Leads    []Lead    `json:"leads,omitempty"`
	Tasks    []Task    `json:"tasks,omitempty"`
}

// Criteria is the search rubric. A pointer on File, so that a file which omits
// the block leaves whatever is configured alone rather than resetting it to
// empty.
type Criteria struct {
	// CompFloor is a pointer for the same reason it is one in the database:
	// omitted means no floor, which is not the same as a floor of zero.
	CompFloor            *int     `json:"comp_floor,omitempty"`
	Currency             string   `json:"currency,omitempty"`
	PreferredCities      []string `json:"preferred_cities,omitempty"`
	RemoteOK             bool     `json:"remote_ok,omitempty"`
	ExcludeDistantOnsite bool     `json:"exclude_distant_onsite,omitempty"`
	ExcludeTitles        []string `json:"exclude_titles,omitempty"`
	PreferredStack       []string `json:"preferred_stack,omitempty"`
	PreferredCompanies   []string `json:"preferred_companies,omitempty"`
}

// Lead is one seeded opportunity. Dates are plain YYYY-MM-DD; nothing in a
// recruiter email is precise enough to justify a timestamp.
type Lead struct {
	Company      string   `json:"company"`
	Title        string   `json:"title,omitempty"`
	Status       string   `json:"status,omitempty"`
	WorkMode     string   `json:"work_mode,omitempty"`
	City         string   `json:"city,omitempty"`
	CompMin      *int     `json:"comp_min,omitempty"`
	CompMax      *int     `json:"comp_max,omitempty"`
	TechStack    []string `json:"tech_stack,omitempty"`
	Source       string   `json:"source,omitempty"`
	SourceDetail string   `json:"source_detail,omitempty"`
	URL          string   `json:"url,omitempty"`
	Notes        string   `json:"notes,omitempty"`
	Grade        string   `json:"grade,omitempty"`
	GradeReasons []string `json:"grade_reasons,omitempty"`
	ReceivedOn   string   `json:"received_on,omitempty"`
	Contact      *Contact `json:"contact,omitempty"`
}

// Contact is the person who sent it.
type Contact struct {
	Name      string `json:"name"`
	Email     string `json:"email,omitempty"`
	Org       string `json:"org,omitempty"`
	RoleTitle string `json:"role_title,omitempty"`
	Phone     string `json:"phone,omitempty"`
	IsAgency  bool   `json:"is_agency,omitempty"`
}

// Task is a next action. Company links it to a seeded lead by name, which is
// friendlier to hand-edit than an ID that does not exist until import time.
type Task struct {
	Title   string `json:"title"`
	DueOn   string `json:"due_on,omitempty"`
	Company string `json:"company,omitempty"`
}

// Result reports what an apply did.
type Result struct {
	CriteriaSet  bool
	LeadsCreated int
	LeadsSkipped int
	TasksCreated int
	TasksSkipped int
}

// Apply reads path and writes its contents into the store.
func Apply(ctx context.Context, s *store.Store, path string, log *slog.Logger) (Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return Result{}, fmt.Errorf("open seed file: %w", err)
	}
	defer func() { _ = f.Close() }()

	return applyReader(ctx, s, f, log)
}

func applyReader(ctx context.Context, s *store.Store, r io.Reader, log *slog.Logger) (Result, error) {
	var file File
	dec := json.NewDecoder(r)
	// A typo in a hand-edited seed file should fail loudly rather than import
	// a lead with a silently dropped salary.
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return Result{}, fmt.Errorf("parse seed file: %w", err)
	}

	var res Result

	if file.Criteria != nil {
		if _, err := s.SaveCriteria(ctx, file.Criteria.toCriteria()); err != nil {
			return res, fmt.Errorf("apply criteria: %w", err)
		}
		res.CriteriaSet = true
	}

	byCompany := make(map[string]string, len(file.Leads))

	for _, sl := range file.Leads {
		l, err := sl.toLead()
		if err != nil {
			return res, fmt.Errorf("lead %q: %w", sl.Company, err)
		}

		// Check before writing anything. Creating the contact first and letting
		// CreateLead fail on the unique index would leave a stray contact row
		// behind on every re-import, because a contact with no email address
		// has nothing for UpsertContact to collapse on.
		switch existing, err := s.FindLead(ctx, sl.Company, sl.Title); {
		case err == nil:
			// Recorded so this lead's tasks still resolve on a re-import.
			byCompany[sl.Company] = existing.ID
			res.LeadsSkipped++
			log.Debug("lead already tracked", "company", sl.Company, "title", sl.Title)
			continue
		case !errors.Is(err, store.ErrNotFound):
			return res, fmt.Errorf("look up lead %q: %w", sl.Company, err)
		}

		if sl.Contact != nil {
			c, err := s.UpsertContact(ctx, track.Contact{
				Name: sl.Contact.Name, Email: sl.Contact.Email, Org: sl.Contact.Org,
				RoleTitle: sl.Contact.RoleTitle, Phone: sl.Contact.Phone,
				IsAgency: sl.Contact.IsAgency,
			})
			if err != nil {
				return res, fmt.Errorf("contact for %q: %w", sl.Company, err)
			}
			l.ContactID = &c.ID
		}

		created, err := s.CreateLead(ctx, l)
		if err != nil {
			return res, fmt.Errorf("create lead %q: %w", sl.Company, err)
		}

		byCompany[sl.Company] = created.ID
		res.LeadsCreated++
	}

	for _, st := range file.Tasks {
		t := track.Task{Title: st.Title}
		if st.DueOn != "" {
			d, err := parseDay(st.DueOn)
			if err != nil {
				return res, fmt.Errorf("task %q: %w", st.Title, err)
			}
			t.DueOn = &d
		}
		if st.Company != "" {
			id, ok := byCompany[st.Company]
			if !ok {
				return res, fmt.Errorf("task %q names company %q, which is not in this file",
					st.Title, st.Company)
			}
			t.LeadID = &id
		}

		// Every task is checked, not just the lead-less ones: a re-import
		// resolves existing leads too, so their tasks reach this point as well.
		exists, err := s.TaskExists(ctx, t.LeadID, t.Title)
		if err != nil {
			return res, fmt.Errorf("check task %q: %w", st.Title, err)
		}
		if exists {
			res.TasksSkipped++
			continue
		}

		if _, err := s.CreateTask(ctx, t); err != nil {
			return res, fmt.Errorf("create task %q: %w", st.Title, err)
		}
		res.TasksCreated++
	}

	return res, nil
}

func (sl Lead) toLead() (track.Lead, error) {
	l := track.Lead{
		Company:      sl.Company,
		Title:        sl.Title,
		Status:       track.Status(sl.Status),
		WorkMode:     track.WorkMode(sl.WorkMode),
		City:         sl.City,
		CompMin:      sl.CompMin,
		CompMax:      sl.CompMax,
		TechStack:    sl.TechStack,
		Source:       track.Source(sl.Source),
		SourceDetail: sl.SourceDetail,
		URL:          sl.URL,
		Notes:        sl.Notes,
		Grade:        sl.Grade,
		GradeReasons: sl.GradeReasons,
	}

	if sl.Company == "" {
		return l, errors.New("company is required")
	}
	// Unknown enum values are a typo in the seed file, and the store would
	// quietly default them. Better to say so.
	if sl.Status != "" && !l.Status.Valid() {
		return l, fmt.Errorf("unknown status %q", sl.Status)
	}
	if sl.WorkMode != "" && !l.WorkMode.Valid() {
		return l, fmt.Errorf("unknown work mode %q", sl.WorkMode)
	}
	if sl.Source != "" && !l.Source.Valid() {
		return l, fmt.Errorf("unknown source %q", sl.Source)
	}
	if sl.ReceivedOn != "" {
		d, err := parseDay(sl.ReceivedOn)
		if err != nil {
			return l, err
		}
		l.ReceivedAt = &d
	}
	return l, nil
}

func parseDay(v string) (time.Time, error) {
	d, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if err != nil {
		return time.Time{}, fmt.Errorf("date %q: want YYYY-MM-DD", v)
	}
	return d, nil
}

func (c Criteria) toCriteria() track.Criteria {
	return track.Criteria{
		CompFloor:            c.CompFloor,
		Currency:             c.Currency,
		PreferredCities:      c.PreferredCities,
		RemoteOK:             c.RemoteOK,
		ExcludeDistantOnsite: c.ExcludeDistantOnsite,
		ExcludeTitles:        c.ExcludeTitles,
		PreferredStack:       c.PreferredStack,
		PreferredCompanies:   c.PreferredCompanies,
	}
}
