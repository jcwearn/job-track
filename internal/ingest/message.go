// Package ingest turns recruiter email into leads.
//
// Two steps, deliberately separate. Parse reads an RFC-822 message down to its
// plain-text body; Extract reads that body for opportunities. Splitting them is
// what lets the extractors be tested against fixture files with no mail server
// anywhere, and what will let a Gmail fetch drop in later without touching any
// of the parsing.
//
// Everything here reads the text/plain part and ignores the HTML. Marketing
// mail is a wall of table markup wrapped around the same words, and the plain
// alternative is the same content with none of the noise -- which is what makes
// a rule-based reader viable at all.
package ingest

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"time"
)

// Message is one parsed email.
type Message struct {
	// ID is the RFC-822 Message-ID, which is what makes re-ingesting the same
	// mailbox idempotent.
	ID        string
	InReplyTo string
	From      Address
	Subject   string
	Date      time.Time
	// Text is the decoded text/plain body.
	Text string
	// Headers keeps the few that classify a message. LinkedIn, for one, says
	// what kind of mail it is sending in X-LinkedIn-Class, which is more
	// reliable than reading the subject.
	Headers map[string]string
}

// Address is a sender.
type Address struct {
	Name  string
	Email string
}

// Domain is the part after the @, lowercased.
func (a Address) Domain() string {
	if i := strings.LastIndex(a.Email, "@"); i >= 0 {
		return strings.ToLower(a.Email[i+1:])
	}
	return ""
}

// keptHeaders are the ones worth carrying past parsing.
var keptHeaders = []string{
	"X-LinkedIn-Class", "X-LinkedIn-Template", "List-Unsubscribe", "Reply-To", "To",
}

// Parse reads one RFC-822 message.
func Parse(r io.Reader) (Message, error) {
	m, err := mail.ReadMessage(r)
	if err != nil {
		return Message{}, fmt.Errorf("read message: %w", err)
	}

	msg := Message{
		ID:        strings.Trim(m.Header.Get("Message-ID"), "<>"),
		InReplyTo: strings.Trim(m.Header.Get("In-Reply-To"), "<>"),
		Subject:   decodeHeader(m.Header.Get("Subject")),
		Headers:   map[string]string{},
	}

	for _, h := range keptHeaders {
		if v := m.Header.Get(h); v != "" {
			msg.Headers[h] = v
		}
	}

	if from, err := m.Header.AddressList("From"); err == nil && len(from) > 0 {
		msg.From = Address{Name: from[0].Name, Email: from[0].Address}
	}
	if d, err := m.Header.Date(); err == nil {
		msg.Date = d
	}

	text, err := plainText(m.Header.Get("Content-Type"), m.Header.Get("Content-Transfer-Encoding"), m.Body)
	if err != nil {
		return msg, err
	}
	msg.Text = text

	return msg, nil
}

// plainText walks the MIME tree and returns the first text/plain part.
//
// First rather than concatenated: multipart/alternative offers the same content
// twice, and taking both would double every body. Nested multiparts are
// recursed into, which is what a forwarded message or an attachment-carrying
// mail actually looks like.
func plainText(contentType, encoding string, body io.Reader) (string, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		// A message with no usable Content-Type is treated as plain text,
		// which is what RFC 2045 says to assume.
		return readBody(body, encoding)
	}

	if !strings.HasPrefix(mediaType, "multipart/") {
		if mediaType == "text/plain" || mediaType == "" {
			return readBody(body, encoding)
		}
		// text/html with no plain alternative. Nothing here reads HTML, so
		// this is empty rather than wrong.
		return "", nil
	}

	boundary := params["boundary"]
	if boundary == "" {
		return "", nil
	}

	mr := multipart.NewReader(body, boundary)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("read part: %w", err)
		}

		text, err := plainText(
			part.Header.Get("Content-Type"),
			part.Header.Get("Content-Transfer-Encoding"),
			part,
		)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(text) != "" {
			return text, nil
		}
	}
}

func readBody(r io.Reader, encoding string) (string, error) {
	if strings.EqualFold(strings.TrimSpace(encoding), "quoted-printable") {
		r = quotedprintable.NewReader(r)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return "", fmt.Errorf("read body: %w", err)
	}
	return string(b), nil
}

// decodeHeader decodes RFC 2047 encoded-words, leaving the raw value when it
// cannot -- a mangled subject is more useful than an empty one.
func decodeHeader(v string) string {
	dec := new(mime.WordDecoder)
	out, err := dec.DecodeHeader(v)
	if err != nil {
		return v
	}
	return out
}
