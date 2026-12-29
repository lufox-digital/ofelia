// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package config

import (
	"fmt"
	"net/mail"
	"strings"
)

const keyEmailTo = "email-to"

// isMailAddress reports whether the mailer (middlewares.Mail) can send to or
// from address. A name, as in "Jörg <joerg@example.com>", and a host name
// without a dot, as in "root@localhost", are allowed.
func isMailAddress(address string) bool {
	// The mailer removes the space around the address and parses it with the
	// same function.
	parsed, err := mail.ParseAddress(strings.TrimSpace(address))
	if err != nil {
		return false
	}

	// The mail server gets the address without the name and without quotes. It
	// refuses a space in it, and the mailer a character outside of ASCII.
	if strings.ContainsFunc(parsed.Address, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return false
	}

	// No host name has a %. In email-to, where the mailer does not replace %s,
	// it is the rest of a template.
	_, domain, _ := strings.CutLast(parsed.Address, "@")
	return !strings.Contains(domain, "%")
}

// isMailSender is isMailAddress for email-from. With a % in it, email-from is a
// format string for the host name, as in "ofelia@%s" (middlewares.Mail.from). It
// has one %s then, and %% for a percent sign. fmt reads any other % as a format
// of its own, for example the "% T" in "100% Team".
func isMailSender(emailFrom string) bool {
	if !strings.Contains(emailFrom, "%") {
		return isMailAddress(emailFrom)
	}

	verbs := strings.ReplaceAll(emailFrom, "%%", "")
	if strings.Count(verbs, "%") != 1 || !strings.Contains(verbs, "%s") {
		return false
	}
	return isMailAddress(fmt.Sprintf(emailFrom, "host"))
}

// validateSenderField validates email-from. It is one address, and only it can
// have a %s for the host name.
func (cv *Validator2) validateSenderField(v *Validator, path, str string) {
	if isMailSender(str) {
		return
	}
	message := invalidEmailMessage
	if strings.Contains(str, "%") {
		message += ", with one %s for the host name and %% for a percent sign"
	}
	v.AddError(path, str, message)
}
