// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package observe

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// MaxTokenLifetime is the longest lifetime Mint accepts for a token.
// Unit: a Go duration, 5 minutes. It matches the 5-minute maximum token
// life the sandbox is to be configured with (the sandbox wiring is
// Planned), so every token this package mints is one the participant
// will take, and a leaked token is useless within 5 minutes. Raising it
// past the participant's setting makes every read fail authorization.
const MaxTokenLifetime = 5 * time.Minute

// secretBytes is how many random bytes are drawn to make the signing
// secret. Unit: bytes; 32 is 256 bits of entropy, the smallest HS256 key
// RFC 7518 section 3.2 allows. They are not stored raw: NewMinter
// base64url-encodes them into 43 ASCII bytes so the value is valid
// UTF-8 and contains no NUL, CR or LF, which the sandbox config check
// would refuse and which the JVM would corrupt as a UTF-8 string.
// audienceBytes is how many random bytes make up the per-run audience.
// Unit: bytes; 16 bytes (128 bits) printed as 22 base64url characters
// (letters, digits, "-" and "_"), so two runs never pick the same
// audience by chance, and the audience stays valid inside a Ledger API
// user ID.
const secretBytes, audienceBytes = 32, 16

// jwtHeader is the base64url form of the fixed JSON Web Token (JWT)
// header {"alg":"HS256","typ":"JWT"}. HS256 means "HMAC with SHA-256":
// the token is signed with a shared secret rather than a key pair. The
// header never changes, so it is encoded once.
var jwtHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

// Minter signs short-lived JWTs for one test suite. A JWT is a signed
// text credential; the participant reads the user it acts as from the
// "sub" (subject) claim, checks the "aud" (audience) claim against the
// audience it was configured with, and refuses it after "exp" (expiry).
// Minted tokens carry no "jti" (JWT ID) claim, so the same token can be
// presented again within its life: at most MaxTokenLifetime (5 minutes),
// and shorter when Mint is called with a shorter ttl. Within a run, a
// token can be presented again until it expires. The per-run audience
// every token carries stops another run's participant from accepting
// it — the Planned sandbox wiring is to configure the participant to
// accept only that audience — and the package is to be used only
// against a loopback sandbox. This package does not check that the
// participant is on loopback. A unique jti is required before any use
// outside a loopback sandbox.
// A Minter can sign a token for any subject, so its Secret is for the
// Planned sandbox wiring only (see Secret).
//
// Each Minter holds its own random secret and audience, made by
// NewMinter, so tokens from one suite are never accepted by another
// suite's sandbox. The zero value is not usable; call NewMinter. A
// Minter is never changed after NewMinter returns, so it is safe to share
// between goroutines.
//
// A Minter holds a function, and Go cannot compare functions: == on two
// Minter values does not compile, and reflect.DeepEqual of two Minters
// from NewMinter is false, because it treats two non-nil functions as
// different. To tell whether two Minters are the same one, compare the
// *Minter pointers.
//
// The secret is held only inside a closure, so no fmt path can print
// it: when fmt prints Minter's fields itself, the closure shows as a
// code address. That happens for %p on a non-pointer value, for every
// %w, and for any verb when the Minter is reached through an unexported
// struct field, because fmt never calls methods through unexported
// fields. %T prints only the type name, and %p on a *Minter prints only
// its address. Every other printing goes to the value-receiver Format,
// which prints the fixed text "observe.Minter{secret:[redacted]}". The
// audience is not secret and may appear in field dumps.
//
// Callers must never pass a Minter or *Minter to text/template,
// html/template, or any other printer that calls methods by name.
// {{.Secret}} on a *Minter calls Secret and writes a decimal byte list
// of the key; {{printf "%s" .Secret}} writes the key as ASCII, and "%x"
// or "%q" write hex or a quoted form. html/template does the same: the
// key is base64url, so HTML escaping does not change it. A Minter value
// passed directly as the template's data does not call Secret, which
// has a pointer receiver, and the template stops with an error that
// does not include the key. A Minter in an addressable slot — a field
// of a pointer-to-struct, or a slice element — does call Secret and
// writes the key. NewMinter returns a *Minter, which is the usual value.
type Minter struct {
	// secret returns a fresh copy of the HMAC signing key: 43 ASCII
	// bytes, the base64url encoding of 32 random bytes (letters,
	// digits, "-" and "_"). The env-var bytes equal the HMAC key. The
	// key lives only in this closure because fmt prints a func value
	// as a code address and never calls it, so a field dump in any
	// verb, at any nesting, shows no key bytes; a []byte, a map, or a
	// pointer to either would be printed. NewMinter always sets it; the
	// zero value's nil func is unusable (Secret and Mint panic on it).
	secret func() []byte
	// audience is the per-run audience every token carries, for example
	// "cdx-run-" followed by 22 base64url characters. The sandbox is to
	// be configured to accept only this value, so a token minted for
	// another run is refused.
	audience string
}

// NewMinter returns a Minter with a fresh secret and a fresh audience,
// both drawn from crypto/rand. The secret is stored as the 43-byte
// base64url form of 32 random bytes, so it is safe to put in an
// environment variable and to use as the HMAC key. Call it once per suite.
//
// The first result is the new Minter, nil on error.
//
// The error result is non-nil only when the system random source fails.
// The caller should stop the run with an environment error, because no
// safe secret can be made.
func NewMinter() (*Minter, error) {
	// buf holds the secret bytes followed by the audience bytes, read in
	// one call so there is one failure point.
	buf := make([]byte, secretBytes+audienceBytes)
	if _, err := rand.Read(buf); err != nil { // the byte count is always len(buf) when err is nil
		return nil, errors.New("observe: cannot read the system random source")
	}
	// sec is the 43-byte ASCII key. Only the closure below holds it, and
	// the closure hands out copies, so no caller can change it.
	sec := []byte(base64.RawURLEncoding.EncodeToString(buf[:secretBytes]))
	return &Minter{secret: func() []byte { return append([]byte(nil), sec...) }, audience: "cdx-run-" + base64.RawURLEncoding.EncodeToString(buf[secretBytes:])}, nil
}

// Audience returns the per-run audience, for example "cdx-run-" and 22
// base64url characters. It is meant for the participant's
// "target-audience" setting, which the Planned sandbox wiring will fill
// in. It is not secret.
func (m *Minter) Audience() string { return m.audience }

// Secret returns a copy of the 43-byte ASCII signing secret. The env-var
// bytes equal the HMAC key. It is meant for the Planned sandbox wiring
// only, which must pass it to the sandbox process through one
// environment variable: never on the command line, in a file, or in a
// log. Give it to no scenario code, error or report: a token signed with
// it for any subject is accepted by this run's participant, so a holder
// can act as any user there, including the administrator.
//
// The result is a new 43-byte slice on every call, so changing it does
// not change the Minter, the key, or the next copy. The caller should
// overwrite it when done if it kept the slice. A text/template or
// html/template that evaluates {{.Secret}} on a *Minter also reaches
// this method (see the Minter type comment).
func (m *Minter) Secret() []byte { return m.secret() }

// Format implements fmt.Formatter with a value receiver, so every verb
// that reaches it prints the fixed text
// "observe.Minter{secret:[redacted]}". It is reached for fmt.Sprint,
// fmt.Println, and verbs such as %v, %+v, %#v, %s, %q, %x, %X and %d on
// a Minter, a *Minter, or an exported or embedded field holding
// either. It is not reached for %T (the type name), for %p on a *Minter
// (address only), for %p on a value or for %w (both dump fields
// through fmt's bad-verb path), or through an unexported field.
// Those field dumps are safe only because the secret is a closure
// (see the secret field). There is no String or GoString method.
//
// f is the fmt state written to; its write error is dropped because
// fmt.Formatter has no error result. The unnamed rune is the verb,
// ignored so every verb that reaches Format prints the same fixed text.
func (Minter) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, "observe.Minter{secret:[redacted]}") }

// Mint returns a signed HS256 JWT whose claims are exactly "aud" (the
// run audience), "sub" (subject) and "exp" (now plus ttl, rounded down to
// a whole second, so never later than ttl from now). The payload has no
// "jti" (JWT ID) claim, so the same token can be presented again within
// its life: at most MaxTokenLifetime (5 minutes), and shorter when the
// caller passes a shorter ttl. Within a run, a token can be presented
// again until it expires. The per-run audience every token carries
// stops another run's participant from accepting it — the Planned
// sandbox wiring is to configure the participant to accept only that
// audience — and the package is to be used only against a loopback
// sandbox. This package does not check that the participant is on
// loopback. A unique jti is required before any use outside a loopback
// sandbox.
//
// subject is the Ledger API user the token acts as, for example
// "cdx-run-0123...-reader-0". Valid values: non-empty. A Ledger API user
// is a named account on one participant that holds rights such as "can
// read as party P".
//
// ttl is the token lifetime. Unit: a Go duration. Valid values: above 0
// and at most MaxTokenLifetime (5 minutes).
//
// The first result is the token, three base64url parts joined by ".". It
// is a credential: never log it or put it in an error. It is empty on
// error.
//
// The error result is non-nil when subject is empty or ttl is out of
// range. The message names the rule and never includes the token or the
// secret; the caller should fix its arguments, because retrying with the
// same values fails the same way.
func (m *Minter) Mint(subject string, ttl time.Duration) (string, error) {
	if subject == "" || ttl <= 0 || ttl > MaxTokenLifetime {
		return "", errors.New("observe: mint needs a non-empty subject and a lifetime above 0 and at most 5 minutes")
	}
	// claims is the JSON payload: exactly the three claims, with "exp" in
	// whole seconds since the Unix epoch (1970-01-01T00:00:00Z).
	// json.Marshal escapes the subject, so no subject can change the
	// claim structure, and it cannot fail on string and integer values.
	claims, _ := json.Marshal(map[string]any{"aud": m.audience, "sub": subject, "exp": time.Now().Add(ttl).Unix()})
	// signed is the "header.claims" text the signature covers.
	signed := jwtHeader + "." + base64.RawURLEncoding.EncodeToString(claims)
	// mac signs with a copy of the key: the env-var bytes equal the
	// HMAC key.
	mac := hmac.New(sha256.New, m.secret())
	mac.Write([]byte(signed)) // a hash.Hash Write never returns an error
	return signed + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
