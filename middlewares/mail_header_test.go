// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package middlewares

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	netmail "net/mail"
	"strings"
	"testing"

	smtp "github.com/emersion/go-smtp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordedMail is one mail as the SMTP server received it, and the log of the
// mailer.
type recordedMail struct {
	from string
	to   []string
	data string
	log  strings.Builder
}

func (r *recordedMail) Mail(from string, _ *smtp.MailOptions) error {
	r.from = from
	return nil
}

func (r *recordedMail) Rcpt(to string, _ *smtp.RcptOptions) error {
	r.to = append(r.to, to)
	return nil
}

func (r *recordedMail) Data(body io.Reader) error {
	raw, err := io.ReadAll(body)
	r.data = string(raw)
	return err
}

func (r *recordedMail) Reset() {}

func (r *recordedMail) Logout() error { return nil }

// sendRecorded sends the mail for a run of the job jobName to a local server.
func sendRecorded(t *testing.T, cfg MailConfig, jobName string) (*recordedMail, error) {
	t.Helper()

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	received := &recordedMail{}
	server := smtp.NewServer(smtp.BackendFunc(func(*smtp.Conn) (smtp.Session, error) { return received, nil }))
	served := make(chan error, 1)
	go func() { served <- server.Serve(ln) }() // ends when ln closes

	ctx, job := setupTestContext(t)
	ctx.Logger = slog.New(slog.NewTextHandler(&received.log, nil))
	job.Name = jobName
	ctx.Start()
	_, err = ctx.Execution.OutputStream.Write([]byte("output"))
	require.NoError(t, err)
	_, err = ctx.Execution.ErrorStream.Write([]byte("error output"))
	require.NoError(t, err)
	ctx.Stop(nil)

	addr, ok := ln.Addr().(*net.TCPAddr)
	require.True(t, ok)
	cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPTLSPolicy = "127.0.0.1", addr.Port, SMTPTLSPolicyNone
	mailer, ok := NewMail(&cfg).(*Mail)
	require.True(t, ok)
	sendErr := mailer.sendMail(ctx)

	require.NoError(t, ln.Close())
	require.ErrorIs(t, <-served, net.ErrClosed)
	return received, sendErr
}

// A name with characters outside of ASCII is encoded, and the address next to
// it stays as it is.
func TestMail_NamesOutsideASCII(t *testing.T) {
	t.Parallel()

	const plain = "ofelia@example.com"

	for name, tc := range map[string]struct {
		from, to string
		wantFrom netmail.Address
		wantTo   []*netmail.Address
	}{
		"receiver with an umlaut": {
			plain, "Jörg Müller <joerg@example.com>",
			netmail.Address{Address: plain},
			[]*netmail.Address{{Name: "Jörg Müller", Address: "joerg@example.com"}},
		},
		"one of two receivers": {
			plain, "Ops Team <ops@example.com>, Jörg <joerg@example.com>",
			netmail.Address{Address: plain},
			[]*netmail.Address{{Name: "Ops Team", Address: "ops@example.com"}, {Name: "Jörg", Address: "joerg@example.com"}},
		},
		"sender with an umlaut": {
			"Nächtliche Jobs <ofelia@example.com>", "ops@example.com",
			netmail.Address{Name: "Nächtliche Jobs", Address: plain},
			[]*netmail.Address{{Address: "ops@example.com"}},
		},
		"name with special characters": {
			`"Müller (Nacht); Team" <ofelia@example.com>`, "ops@example.com",
			netmail.Address{Name: "Müller (Nacht); Team", Address: plain},
			[]*netmail.Address{{Address: "ops@example.com"}},
		},
		"name with a backslash": {
			plain, `"FIRMA\\jörg" <joerg@example.com>, ops@example.com`,
			netmail.Address{Address: plain},
			[]*netmail.Address{{Name: `FIRMA\jörg`, Address: "joerg@example.com"}, {Address: "ops@example.com"}},
		},
		"other script, long name": {
			plain, strings.Repeat("運用チーム", 12) + " <ops@example.com>",
			netmail.Address{Address: plain},
			[]*netmail.Address{{Name: strings.Repeat("運用チーム", 12), Address: "ops@example.com"}},
		},
		"list with line breaks": {
			plain, "ops@example.com,\nJörg <joerg@example.com>,\r\nalerts@example.com\n",
			netmail.Address{Address: plain},
			[]*netmail.Address{{Address: "ops@example.com"}, {Name: "Jörg", Address: "joerg@example.com"}, {Address: "alerts@example.com"}},
		},
		"plain addresses": {
			plain, "ops@example.com, alerts@example.com",
			netmail.Address{Address: plain},
			[]*netmail.Address{{Address: "ops@example.com"}, {Address: "alerts@example.com"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := sendRecorded(t, MailConfig{EmailFrom: tc.from, EmailTo: tc.to}, "backup")
			require.NoError(t, err)

			assert.Equal(t, tc.wantFrom.Address, got.from, "the sender for the server")
			envelope := make([]string, 0, len(tc.wantTo))
			for _, address := range tc.wantTo {
				envelope = append(envelope, address.Address)
			}
			assert.Equal(t, envelope, got.to, "the receivers for the server")

			msg, err := netmail.ReadMessage(strings.NewReader(got.data))
			require.NoError(t, err)
			from, err := msg.Header.AddressList("From")
			require.NoError(t, err)
			assert.Equal(t, []*netmail.Address{&tc.wantFrom}, from)
			to, err := msg.Header.AddressList("To")
			require.NoError(t, err)
			assert.Equal(t, tc.wantTo, to)
		})
	}
}

// An address with a character outside of ASCII that cannot be sent to is left out,
// with an error in the log, and the other receivers get the mail.
func TestMail_OtherReceiversGetTheMail(t *testing.T) {
	t.Parallel()

	got, err := sendRecorded(t, MailConfig{
		EmailFrom: "ofelia@example.com",
		EmailTo:   "jörg@example.com, ops@example.com, Ops <ops@müller.example>, Jörg joerg@example.com, Jörg <joerg@example.com>",
	}, "backup")
	require.NoError(t, err)
	assert.Equal(t, []string{"ops@example.com", "joerg@example.com"}, got.to)

	msg, err := netmail.ReadMessage(strings.NewReader(got.data))
	require.NoError(t, err)
	to, err := msg.Header.AddressList("To")
	require.NoError(t, err)
	assert.Equal(t, []*netmail.Address{{Address: "ops@example.com"}, {Name: "Jörg", Address: "joerg@example.com"}}, to)

	assert.Equal(t, 3, strings.Count(got.log.String(), "level=ERROR"), got.log.String())
	for _, address := range []string{"jörg@example.com", "ops@müller.example", "Jörg joerg@example.com"} {
		assert.Contains(t, got.log.String(), address)
	}
}

// An address itself cannot have characters outside of ASCII. Without another
// receiver, or with such a sender, the mail does not leave.
func TestMail_AddressOutsideASCIIIsNotSent(t *testing.T) {
	t.Parallel()

	for name, cfg := range map[string]MailConfig{
		"receiver":         {EmailFrom: "ofelia@example.com", EmailTo: "jörg@example.com"},
		"all receivers":    {EmailFrom: "ofelia@example.com", EmailTo: "jörg@example.com, ops@müller.example"},
		"receiver, domain": {EmailFrom: "ofelia@example.com", EmailTo: "Ops <ops@müller.example>"},
		"sender":           {EmailFrom: "jörg@example.com", EmailTo: "ops@example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := sendRecorded(t, cfg, "backup")
			require.ErrorIs(t, err, errMailAddressNotASCII)
			assert.Empty(t, got.from)
			assert.Empty(t, got.to)
		})
	}
}

// A long list of receivers is folded into lines.
func TestMail_LongListOfReceivers(t *testing.T) {
	t.Parallel()

	for name, entry := range map[string]string{
		"plain":     "someone%d@example.com",
		"with name": "Person %d <someone%[1]d@example.com>",
		"umlaut":    "Jörg %d <someone%[1]d@example.com>",
	} {
		for _, separator := range []string{",", ", "} {
			t.Run(fmt.Sprintf("%s, separator %q", name, separator), func(t *testing.T) {
				t.Parallel()

				entries := make([]string, 60)
				for i := range entries {
					entries[i] = fmt.Sprintf(entry, i)
				}
				got, err := sendRecorded(t, MailConfig{EmailFrom: "ofelia@example.com", EmailTo: strings.Join(entries, separator)}, "backup")
				require.NoError(t, err)
				assert.Len(t, got.to, len(entries))

				header, _, found := strings.Cut(got.data, "\r\n\r\n")
				require.True(t, found)
				for line := range strings.SplitSeq(header, "\r\n") {
					assert.LessOrEqual(t, len(line), 100, "the line is not folded: %s", line)
				}
			})
		}
	}
}

// A subject is plain text: the characters of its values stay as they are.
func TestMail_Subject(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		template string
		err      error
		want     string
	}{
		{"", nil, "[Execution successful] Job R&D+ \"nightly\" finished in "},
		{"[{{status .Execution}}] <{{.Job.GetName}}>", nil, `[successful] <R&D+ "nightly">`},
		{"Q&A: {{.Job.GetName}}: {{.Execution.Error}}", errors.New("exit <1> isn't 0"), `Q&A: R&D+ "nightly": exit <1> isn't 0`},
		{"{{status .Execution}}: {{.Execution.Error}}.", nil, "successful: ."},
		{"{{status .Execution}} https://example.com/?a=1&section=2", nil, "successful https://example.com/?a=1&section=2"},
	} {
		t.Run(tc.template, func(t *testing.T) {
			t.Parallel()

			ctx, job := setupTestContext(t)
			job.Name = `R&D+ "nightly"`
			ctx.Start()
			ctx.Stop(tc.err)
			mailer, ok := NewMail(&MailConfig{EmailTo: "ops@example.com", EmailSubject: tc.template}).(*Mail)
			require.True(t, ok)
			assert.True(t, strings.HasPrefix(mailer.subject(ctx), tc.want), mailer.subject(ctx))
		})
	}
}

// The name of the job is in the subject and in the names of the attachments.
func TestMail_JobNameInHeaders(t *testing.T) {
	t.Parallel()

	for jobName, fileName := range map[string]string{
		"backup":             "backup",
		"nightly backup":     "nightly backup",
		"cologne/backup":     "backup",
		"Tägliche Sicherung": "Tägliche Sicherung",
		"Köln/Sicherung":     "Sicherung",
		`backup "full"`:      `backup "full"`,
		`a\b`:                `a\b`,
		"R&D":                "R&D",
		"a\r\nX-Other: b":    "a\r\nX-Other: b",
	} {
		t.Run(jobName, func(t *testing.T) {
			t.Parallel()

			got, err := sendRecorded(t, MailConfig{EmailFrom: "ofelia@example.com", EmailTo: "ops@example.com"}, jobName)
			require.NoError(t, err)

			msg, err := netmail.ReadMessage(strings.NewReader(got.data))
			require.NoError(t, err)
			subject, err := (&mime.WordDecoder{}).DecodeHeader(msg.Header.Get("Subject"))
			require.NoError(t, err)
			assert.Contains(t, subject, "Job "+jobName+" finished")
			assert.Empty(t, msg.Header.Get("X-Other"))

			_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
			require.NoError(t, err)
			parts := multipart.NewReader(msg.Body, params["boundary"])
			var files []string
			for {
				part, err := parts.NextRawPart()
				if errors.Is(err, io.EOF) {
					break
				}
				require.NoError(t, err)
				for key, values := range part.Header {
					assert.True(t, isASCII(strings.Join(values, "")), "%s: %q", key, values)
				}
				assert.Empty(t, part.Header.Get("X-Other"))
				if disposition := part.Header.Get("Content-Disposition"); disposition != "" {
					kind, params, err := mime.ParseMediaType(disposition)
					require.NoError(t, err, disposition)
					assert.Equal(t, "attachment", kind)
					files = append(files, params["filename"])
					assert.NotEmpty(t, part.Header.Get("Content-Type"))
					if jobName == `a\b` { // the parser also accepts it without the escape
						assert.Contains(t, disposition, `filename="a\\b_`)
					}
					if jobName == "nightly backup" { // as the library writes it
						assert.Equal(t, `attachment; filename="`+params["filename"]+`"`, disposition)
						assert.Contains(t, part.Header.Get("Content-Type"), `; name="`+params["filename"]+`"`)
					}
				}
			}
			require.Len(t, files, 3)
			for i, suffix := range []string{".stdout.log", ".stderr.log", ".stderr.json"} {
				assert.True(t, strings.HasPrefix(files[i], fileName+"_"), files[i])
				assert.True(t, strings.HasSuffix(files[i], suffix), files[i])
			}
		})
	}
}
