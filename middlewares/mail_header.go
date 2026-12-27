// Copyright (c) 2026 Lufox Digital GmbH
// SPDX-License-Identifier: MIT

package middlewares

import (
	"errors"
	"fmt"
	"mime"
	netmail "net/mail"
	"path/filepath"
	"strings"

	mail "github.com/go-mail/mail/v2"
)

// errMailAddressNotASCII reports an address that needs a mail server with the
// SMTPUTF8 extension. The mailer does not support that.
var errMailAddressNotASCII = errors.New("only the name of a mail address can have characters outside of ASCII")

// headerAddress returns address, with or without a name, in the form for a mail
// header. The mail library encodes a header value with a character outside of
// ASCII as a whole, the address included. So the name is encoded here, and the
// library finds nothing left to encode.
func headerAddress(address string) (string, error) {
	address = strings.TrimSpace(address)
	if isASCII(address) {
		return address, nil
	}

	parsed, err := netmail.ParseAddress(address)
	if err != nil {
		return "", fmt.Errorf("parse mail address %q: %w", address, err)
	}
	if !isASCII(parsed.Address) {
		return "", fmt.Errorf("%w: %q", errMailAddressNotASCII, parsed.Address)
	}
	// Base64, because the encoder for the quoted form leaves a backslash as it is.
	name := mime.BEncoding.Encode("utf-8", parsed.Name)
	return name + " " + (&netmail.Address{Address: parsed.Address}).String(), nil
}

// headerAddresses is headerAddress for a list, separated by commas. It leaves out
// the addresses that headerAddress refuses and returns an error for each. The
// mail library checks an address in ASCII, and one that is not valid stops the
// whole mail.
func headerAddresses(list string) (addresses []string, leftOut []error) {
	for address := range strings.SplitSeq(list, ",") {
		formatted, err := headerAddress(address)
		if err != nil {
			leftOut = append(leftOut, err)
			continue
		}
		if len(addresses) > 0 {
			// The mail library folds a long header only at a space in a value.
			formatted = " " + formatted
		}
		addresses = append(addresses, formatted)
	}
	return addresses, leftOut
}

// attachmentHeaders sets the headers with the file name of an attachment, which
// has the name of the job in it. The mail library writes the name between quotes
// as it is. That is wrong for a character outside of ASCII, a control character,
// a quote and a backslash, so a name with one of them gets its headers here.
func attachmentHeaders(name string) mail.FileSetting {
	name = filepath.Base(name) // as the library does
	if !strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r > '~' || r == '"' || r == '\\' }) {
		return mail.SetHeader(nil)
	}

	contentType := mime.TypeByExtension(filepath.Ext(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return mail.SetHeader(map[string][]string{
		"Content-Type":        {contentType},
		"Content-Disposition": {mime.FormatMediaType("attachment", map[string]string{"filename": name})},
	})
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
