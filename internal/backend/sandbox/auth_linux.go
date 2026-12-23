// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

const (
	// MaxAuthTokenLife is the longest JSON Web Token (JWT) lifetime allowed
	// by AuthConfig. Unit: Go duration (5 minutes), matching Canton's
	// default max-token-lifetime on LedgerApiServerConfig. Longer lifetimes
	// are refused so an accidentally leaked per-run token expires quickly.
	MaxAuthTokenLife = 5 * time.Minute

	// MinAuthSecretBytes is the shortest Hash-based Message Authentication
	// Code using SHA-256 (HS256) signing key allowed by AuthConfig. Unit:
	// bytes (32 bytes, 256 bits), matching RFC 7518 section 3.2 so brute
	// force guessing is impractical even for an ephemeral sandbox run.
	MinAuthSecretBytes = 32

	// maxAuthAudienceBytes bounds TargetAudience length so a caller cannot
	// write an arbitrarily large Human-Optimized Config Object Notation
	// (HOCON) string into the sandbox scratch directory. Unit: bytes.
	maxAuthAudienceBytes = 256

	// authConfigFileName is the name of the generated HOCON file placed
	// inside a sandbox run's private 0700 scratch directory.
	authConfigFileName = "auth.conf"

	// authEnvPrefix is the fixed prefix for the single per-run environment
	// variable that carries the ephemeral HMAC secret to the child process.
	// It contains "SECRET" so envDenied always blocks callers from setting
	// it through Config.Env.
	authEnvPrefix = "CDX_SANDBOX_AUTH_SECRET_"

	// authEnvSuffixBytes is the count of random bytes appended in uppercase
	// hexadecimal to authEnvPrefix. Unit: bytes (8 bytes = 16 hex chars).
	authEnvSuffixBytes = 8
)

// AuthConfig holds the per-run HS256 JWT settings Start writes into a
// sandbox-only HOCON auth file, using Canton's unsafe-jwt-hmac-256
// type name. It is not for production. A zero value is rejected. A
// participant is the Canton node that hosts parties and serves the
// Ledger Application Programming Interface (API). Whether Canton loads
// that file, expands ${?VAR}, and enforces tokens is unverified until
// live sdk CI.
//
// Setting Config.Auth causes Start to write a mode-0600 HOCON file in the
// sandbox scratch directory that references the signing secret only via an
// environment-variable substitution (${?VAR}), pass "-c <file>" to dpm, and
// inject that single generated variable into the child environment.
// Teardown removes the file and process but does not zero Secret in memory.
type AuthConfig struct {
	// TargetAudience is the required "aud" (audience) claim every JWT
	// presented to this sandbox must carry. Format: 1 to 256 printable ASCII
	// characters without spaces, controls, quotes, backslashes, "$", "{",
	// "}", or "#" so it stays a literal HOCON string. Example:
	// "cdx-run-example". Must be non-empty.
	TargetAudience string

	// MaxTokenLife is the lifetime Start writes as "max-token-life" in
	// the generated HOCON file. Unit: Go duration. Valid values: at least
	// 1 millisecond and at most MaxAuthTokenLife (5 minutes). Zero and
	// negative values are rejected. Whether Canton accepts and enforces
	// that value is unverified until live sdk CI.
	MaxTokenLife time.Duration

	// Secret holds the ephemeral HS256 signing key in memory only. Format:
	// at least MinAuthSecretBytes (32) bytes of valid Unicode Transformation
	// Format 8 (UTF-8) without NUL (0x00), "\r", or "\n", because Linux
	// process creation forbids NUL in environment strings and Canton's
	// HMAC256 verifier decodes the environment string as UTF-8. Never log,
	// print, or write Secret to disk.
	Secret []byte
}

// String formats AuthConfig with Secret replaced by "[redacted]" so printing
// or logging the struct never exposes signing key bytes.
//
// The result is a single-line summary safe for logs and errors.
func (a AuthConfig) String() string {
	// aud is sanitized before formatting so control bytes in invalid inputs
	// cannot alter terminal output.
	aud := sanitize.String(a.TargetAudience)
	return fmt.Sprintf("sandbox.AuthConfig{TargetAudience:%s, MaxTokenLife:%s, Secret:[redacted]}", aud, a.MaxTokenLife)
}

// GoString formats AuthConfig for "%#v" verbs with Secret replaced by
// "[redacted]" so debug formatting never exposes signing key bytes.
//
// The result matches String. fmt calls Format, not GoString, when both
// exist; GoString stays for callers that invoke it directly.
func (a AuthConfig) GoString() string {
	return a.String()
}

// Format implements fmt.Formatter so every verb redacts Secret. String and
// GoString cover %v, %+v, %#v, %s, %q, and %x, but not %d. Without Format,
// %d prints Secret as decimal bytes.
//
// f is the destination fmt provides. verb is ignored: %d and every other
// verb write the same redacted summary as String, so fmt cannot fall
// through to the raw field dump.
func (a AuthConfig) Format(f fmt.State, verb rune) {
	// verb is part of the Formatter signature. It is unused on purpose.
	_ = verb
	// The blank identifier discards the short-write count. The summary
	// contains no Secret bytes, so a short write cannot leak them either.
	_, _ = f.Write([]byte(a.String()))
}

// normalizeCopy validates AuthConfig and returns an isolated copy. It uses
// the Fail closed pattern: any missing audience, MaxTokenLife outside
// [1ms, MaxAuthTokenLife], short key, NUL/newline byte, or invalid UTF-8
// key is rejected with ErrConfig before launching a child.
//
// The first result is the normalized copy with its own copy of Secret, or
// nil on error.
//
// The error result wraps ErrConfig when any field is invalid and never
// includes Secret bytes.
func (a *AuthConfig) normalizeCopy() (*AuthConfig, error) {
	if !validTargetAudience(a.TargetAudience) {
		return nil, fmt.Errorf("%w: auth target-audience must be 1..%d safe printable ASCII characters", ErrConfig, maxAuthAudienceBytes)
	}
	// life is the caller-supplied maximum token lifetime; values <= 0 are rejected.
	life := a.MaxTokenLife
	if life < time.Millisecond || life > MaxAuthTokenLife {
		return nil, fmt.Errorf("%w: auth max-token-life %s must be in [1ms, %s]", ErrConfig, life, MaxAuthTokenLife)
	}
	if len(a.Secret) < MinAuthSecretBytes {
		return nil, fmt.Errorf("%w: auth secret must be at least %d bytes", ErrConfig, MinAuthSecretBytes)
	}
	if bytes.IndexByte(a.Secret, 0) >= 0 || bytes.ContainsAny(a.Secret, "\r\n") {
		return nil, fmt.Errorf("%w: auth secret must not contain NUL or newline bytes", ErrConfig)
	}
	if !utf8.Valid(a.Secret) {
		return nil, fmt.Errorf("%w: auth secret must be valid UTF-8", ErrConfig)
	}
	// secretCopy isolates the key from caller slice mutations after Start.
	secretCopy := append([]byte(nil), a.Secret...)
	return &AuthConfig{
		TargetAudience: a.TargetAudience,
		MaxTokenLife:   life,
		Secret:         secretCopy,
	}, nil
}

// validTargetAudience reports whether aud is a safe, non-empty HOCON string
// literal value for Canton's target-audience setting.
//
// aud is the candidate audience string. Valid values: 1 to 256 printable
// non-space ASCII bytes, excluding quotes, backslashes, "$", "{", "}", "#".
//
// The result is true only when every byte satisfies that character set.
func validTargetAudience(aud string) bool {
	if aud == "" || len(aud) > maxAuthAudienceBytes {
		return false
	}
	// i indexes each byte in aud because only 7-bit ASCII is allowed.
	for i := 0; i < len(aud); i++ {
		// b is the current ASCII byte under inspection.
		b := aud[i]
		if b <= 0x20 || b >= 0x7f {
			return false
		}
		switch b {
		case '"', '\\', '$', '{', '}', '#':
			return false
		}
	}
	return true
}

// formatCantonDuration formats d as a single-unit duration string
// (for example "5m", "90s", or "1500ms") rather than Go's compound
// "1m30s" form, which is the shape we write as max-token-life.
// Whether Canton's NonNegativeDuration parser accepts these strings
// is unverified until live sdk CI.
//
// d is a positive duration of at least 1 millisecond.
//
// The result is a single integer followed by "m", "s", or "ms".
func formatCantonDuration(d time.Duration) string {
	switch {
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	case d%time.Second == 0:
		return strconv.FormatInt(int64(d/time.Second), 10) + "s"
	default:
		return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
	}
}

// generateAuthEnvVar creates a unique uppercase environment variable name
// prefixed with authEnvPrefix using the operating system's cryptographic
// random source.
//
// The first result is the variable name, or empty on error.
//
// The error result is non-nil only when crypto/rand fails.
func generateAuthEnvVar() (string, error) {
	// buf receives random suffix bytes for the generated variable name.
	var buf [authEnvSuffixBytes]byte
	// err is a crypto/rand failure; the blank identifier discards the byte count.
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("%w: generate auth env name: %v", ErrConfig, err)
	}
	return authEnvPrefix + strings.ToUpper(hex.EncodeToString(buf[:])), nil
}

// renderAuthHOCON builds the sandbox-only HOCON text Start writes to
// auth.conf: an unsafe-jwt-hmac-256 auth-services entry with an
// environment-variable substitution placeholder (${?envVar}), an
// explicit target-audience, and a bounded max-token-life. Whether
// Canton merges and honors this file is unverified until live sdk CI.
//
// envVar is the generated environment variable name (never the secret).
// targetAudience is the validated per-run audience string.
// maxTokenLife is the validated token lifetime (<= MaxAuthTokenLife).
//
// The result is the complete HOCON text ready to write to auth.conf.
func renderAuthHOCON(envVar, targetAudience string, maxTokenLife time.Duration) string {
	// hoconFmt is the exact Canton HOCON template written to auth.conf.
	const hoconFmt = "# Generated per-run sandbox Ledger API auth config (sandbox-only).\ncanton {\n  participants {\n    sandbox {\n      ledger-api {\n        auth-services = [{\n          type = unsafe-jwt-hmac-256\n          secret = ${?%s}\n          target-audience = %q\n          max-token-life = %q\n        }]\n      }\n    }\n  }\n}\n"
	return fmt.Sprintf(hoconFmt, envVar, targetAudience, formatCantonDuration(maxTokenLife))
}

// authConfigError wraps a filesystem error as ErrConfig after sanitizing
// path and control bytes from *os.PathError (or any other error text).
//
// op is the failing step ("create" or "write").
// err is the raw filesystem error and may contain a TempDir or TMPDIR path.
//
// The result always wraps ErrConfig and never includes unsanitized path bytes.
func authConfigError(op string, err error) error {
	return fmt.Errorf("%w: %s auth config: %s", ErrConfig, op, sanitize.String(err.Error()))
}

// writeAuthConfigFile creates auth.conf inside dir with exclusive flags
// (no symlinks) and strict mode 0600, writing body without any secret literal.
//
// dir is the per-sandbox 0700 scratch directory created by startOnce.
// body is the rendered HOCON text from renderAuthHOCON.
//
// The first result is the path to the created file, empty on error.
//
// The error result wraps ErrConfig if creating, setting mode 0600, writing,
// or closing fails, removing any partial file first.
func writeAuthConfigFile(dir, body string) (string, error) {
	// path is the target auth.conf location inside the scratch directory.
	path := filepath.Join(dir, authConfigFileName)
	// fd is opened exclusively with O_NOFOLLOW so a planted symlink fails.
	// err is a failure creating auth.conf, if any.
	fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return "", authConfigError("create", err)
	}
	// f wraps fd so Chmod, WriteString, and Close share one handle.
	f := os.NewFile(uintptr(fd), path)
	// err tracks explicit mode 0600 enforcement, writing, and closing.
	if err = f.Chmod(0o600); err == nil {
		// The blank identifier discards the write byte count; err is a write failure.
		_, err = f.WriteString(body)
	}
	// closeErr is the error from closing the file descriptor, if any.
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		// The blank identifier discards the remove error after a write failure.
		_ = os.Remove(path)
		return "", authConfigError("write", err)
	}
	return path, nil
}

// redactAuthSecret replaces every occurrence of secret in s (both raw and
// sanitized forms) with "[redacted]". It implements the Sanitize at the
// boundary pattern so child stderr lines never leak the injected env secret
// through Sandbox log tails.
//
// s is one untrusted log line or tail segment.
// secret is the in-memory signing secret slice (may be nil/empty).
//
// The result is s with any exact match of secret replaced by "[redacted]".
func redactAuthSecret(s string, secret []byte) string {
	if len(secret) == 0 || s == "" {
		return s
	}
	// rawSecret is the exact string form injected into the child environment.
	rawSecret := string(secret)
	// out tracks s after replacing rawSecret.
	out := strings.ReplaceAll(s, rawSecret, "[redacted]")
	// cleanSecret is the sanitized secret form in case sanitize.String ran first.
	cleanSecret := sanitize.String(rawSecret)
	if cleanSecret != "" && cleanSecret != rawSecret {
		out = strings.ReplaceAll(out, cleanSecret, "[redacted]")
	}
	return out
}
