// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeTestSecret is an intentionally fake HS256 key used only in tests.
// Length: 43 ASCII bytes (344 bits), meeting the 32-byte minimum.
var fakeTestSecret = []byte("cdx-fake-test-hmac-secret-not-a-real-key-01")

// TestAuthConfigValidation verifies that invalid auth settings fail closed
// with ErrConfig, MaxTokenLife <= 0 is rejected (no zero default),
// and formatting AuthConfig never exposes Secret bytes.
func TestAuthConfigValidation(t *testing.T) {
	t.Parallel()
	// cases holds one table row per invalid or boundary AuthConfig input.
	cases := []struct {
		name    string      // sentence describing the condition under test
		auth    *AuthConfig // candidate AuthConfig passed into Config.Auth
		wantErr bool        // whether Start must reject the config with ErrConfig
	}{
		{"rejects an empty target audience", &AuthConfig{TargetAudience: "", MaxTokenLife: time.Minute, Secret: fakeTestSecret}, true},
		{"rejects a target audience with spaces", &AuthConfig{TargetAudience: "bad audience", MaxTokenLife: time.Minute, Secret: fakeTestSecret}, true},
		{"rejects a target audience with quotes that could break HOCON strings", &AuthConfig{TargetAudience: `aud"inject`, MaxTokenLife: time.Minute, Secret: fakeTestSecret}, true},
		{"rejects a target audience with substitution syntax", &AuthConfig{TargetAudience: "${OTHER}", MaxTokenLife: time.Minute, Secret: fakeTestSecret}, true},
		{"rejects a target audience longer than 256 bytes", &AuthConfig{TargetAudience: strings.Repeat("a", 257), MaxTokenLife: time.Minute, Secret: fakeTestSecret}, true},
		{"rejects a negative maximum token lifetime", &AuthConfig{TargetAudience: "cdx-run-test", MaxTokenLife: -time.Second, Secret: fakeTestSecret}, true},
		{"rejects a sub-millisecond maximum token lifetime", &AuthConfig{TargetAudience: "cdx-run-test", MaxTokenLife: 500 * time.Microsecond, Secret: fakeTestSecret}, true},
		{"rejects a maximum token lifetime above five minutes", &AuthConfig{TargetAudience: "cdx-run-test", MaxTokenLife: MaxAuthTokenLife + time.Second, Secret: fakeTestSecret}, true},
		{"rejects an empty signing secret", &AuthConfig{TargetAudience: "cdx-run-test", MaxTokenLife: time.Minute, Secret: nil}, true},
		{"rejects a signing secret shorter than 32 bytes", &AuthConfig{TargetAudience: "cdx-run-test", MaxTokenLife: time.Minute, Secret: []byte("cdx-fake-short-secret")}, true},
		{"rejects a signing secret containing a NUL byte", &AuthConfig{TargetAudience: "cdx-run-test", MaxTokenLife: time.Minute, Secret: append(bytes.Clone(fakeTestSecret), 0x00)}, true},
		{"rejects a signing secret containing a newline", &AuthConfig{TargetAudience: "cdx-run-test", MaxTokenLife: time.Minute, Secret: append(bytes.Clone(fakeTestSecret), '\n')}, true},
		{"rejects a signing secret that is not valid UTF-8", &AuthConfig{TargetAudience: "cdx-run-test", MaxTokenLife: time.Minute, Secret: append(bytes.Clone(fakeTestSecret), 0xff, 0xfe)}, true},
		{"rejects a zero maximum token lifetime", &AuthConfig{TargetAudience: "cdx-run-test", MaxTokenLife: 0, Secret: fakeTestSecret}, true},
		{"accepts a five-minute maximum token lifetime", &AuthConfig{TargetAudience: "cdx-run-test", MaxTokenLife: MaxAuthTokenLife, Secret: fakeTestSecret}, false},
	}
	// tc is one AuthConfig validation case from the table above.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// cfg is a fake-dpm sandbox configuration exercising one AuthConfig case.
			cfg := testConfig(t, "auth-val", "ok")
			cfg.Auth = tc.auth
			// s and err record the Start outcome; any started sandbox is stopped.
			s, err := Start(context.Background(), cfg)
			if s != nil {
				t.Cleanup(func() { _ = s.Stop() })
			}
			if tc.wantErr {
				if !errors.Is(err, ErrConfig) || strings.Contains(err.Error(), string(fakeTestSecret)) {
					t.Fatalf("Start = %v, want ErrConfig without secret", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			// raw is the generated HOCON text; rerr is a read failure, if any.
			raw, rerr := os.ReadFile(s.authPath)
			if rerr != nil || !strings.Contains(string(raw), `max-token-life = "5m"`) {
				t.Fatalf("read=%v raw:\n%s", rerr, raw)
			}
		})
	}
	// sample checks String and GoString formatting for Secret redaction.
	sample := AuthConfig{TargetAudience: "cdx-run-redact", MaxTokenLife: 2 * time.Minute, Secret: bytes.Clone(fakeTestSecret)}
	// formatted is one of %v, %#v, and %+v renderings that must redact Secret.
	for _, formatted := range []string{fmt.Sprint(sample), fmt.Sprintf("%#v", sample), fmt.Sprintf("%+v", &sample)} {
		if strings.Contains(formatted, string(fakeTestSecret)) || !strings.Contains(formatted, "[redacted]") {
			t.Fatalf("formatted AuthConfig bad redaction: %s", formatted)
		}
	}
}

// TestStartWithAuthWritesSecureHOCONAndInjectsSingleEnvVar verifies mode-0600
// placeholder-only HOCON generation, -c <file> argv, single env var injection,
// slice isolation, and cleanup on Stop.
func TestStartWithAuthWritesSecureHOCONAndInjectsSingleEnvVar(t *testing.T) {
	// parentCanary confirms secret-named parent vars do not leak to the child.
	const parentCanary = "CDX_PARENT_LEAK_SECRET"
	t.Setenv(parentCanary, "cdx-fake-parent-canary-value")

	// secretCopy is overwritten after Start to verify internal slice isolation.
	secretCopy := bytes.Clone(fakeTestSecret)
	// cfg is a fake-dpm sandbox configuration with Config.Auth set.
	cfg := testConfig(t, "auth-ok", "auth-inspect")
	cfg.Auth = &AuthConfig{TargetAudience: "cdx-run-per-run-aud", MaxTokenLife: 90 * time.Second, Secret: secretCopy}

	// s is the running sandbox instance inspected before Stop removes work.
	s := startOK(t, cfg)
	clear(secretCopy)

	// fi and hoconBytes verify mode 0600 regular file and literal-free HOCON.
	if fi, err := os.Lstat(s.authPath); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
		t.Fatalf("auth config stat = (%v, %v), want regular 0600", fi, err)
	}
	// hoconBytes holds the generated auth.conf contents; err is a read failure.
	hoconBytes, err := os.ReadFile(s.authPath)
	if err != nil || bytes.Contains(hoconBytes, fakeTestSecret) {
		t.Fatalf("ReadFile(%s) err=%v or leaked literal secret", s.authPath, err)
	}
	// hocon holds the generated auth.conf text.
	hocon := string(hoconBytes)
	// want is one required substring of the generated HOCON text.
	for _, want := range []string{"canton {", "participants {", "sandbox {", "ledger-api {",
		"auth-services = [{", "type = unsafe-jwt-hmac-256", "secret = ${?CDX_SANDBOX_AUTH_SECRET_",
		`target-audience = "cdx-run-per-run-aud"`, `max-token-life = "90s"`} {
		if !strings.Contains(hocon, want) {
			t.Fatalf("HOCON missing %q:\n%s", want, hocon)
		}
	}

	// logBytes holds the fake dpm output checked for argv, env, and SHA-256.
	logBytes, err := os.ReadFile(s.logPath)
	if err != nil || bytes.Contains(logBytes, fakeTestSecret) {
		t.Fatalf("ReadFile(%s) err=%v or contains secret", s.logPath, err)
	}
	// sum, wantHash, authVars, sawArgv, sawEnvNames track child checks.
	sum := sha256.Sum256(fakeTestSecret)
	wantHash := hex.EncodeToString(sum[:])
	var authVars int
	var sawArgv, sawEnvNames bool
	// line is one fake-dpm log line inspected for argv, env, and digest checks.
	for _, line := range strings.Split(string(logBytes), "\n") {
		switch {
		case strings.HasPrefix(line, "auth-argv: "):
			sawArgv = true
			if !strings.Contains(line, "-c "+s.authPath) || strings.Contains(line, string(fakeTestSecret)) {
				t.Fatalf("bad argv: %q", line)
			}
		case strings.HasPrefix(line, "auth-secret: "):
			authVars++
			// k is the generated env var name; gotHash is the child secret SHA-256; ok is the cut.
			k, gotHash, ok := strings.Cut(strings.TrimPrefix(line, "auth-secret: "), "=")
			if !ok || !strings.Contains(hocon, "${?"+k+"}") || gotHash != wantHash {
				t.Fatalf("bad auth-secret line %q (want %s)", line, wantHash)
			}
		case strings.HasPrefix(line, "env-names: "):
			sawEnvNames = true
			if strings.Contains(","+strings.TrimPrefix(line, "env-names: ")+",", ","+parentCanary+",") {
				t.Fatalf("parent canary leaked to child: %s", line)
			}
		}
	}
	if !sawArgv || !sawEnvNames || authVars != 1 {
		t.Fatalf("sawArgv=%v sawEnvNames=%v authVars=%d; log:\n%s", sawArgv, sawEnvNames, authVars, logBytes)
	}
	// authPath is saved before Stop deletes the sandbox scratch directory.
	authPath := s.authPath
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := os.Lstat(authPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("auth config %s still present after Stop: %v", authPath, err)
	}
	assertGone(t, cfg, s.Pid())
}

// TestAuthDoesNotWeakenEnvDenied verifies Config.Env still rejects secrets
// and loader overrides even when Config.Auth is set.
func TestAuthDoesNotWeakenEnvDenied(t *testing.T) {
	t.Parallel()
	// canaryVal must never appear in the error message returned by Start.
	const canaryVal = "cdx-fake-denied-env-value"
	// key is one Config.Env name that envDenied must still reject when Auth is set.
	for _, key := range []string{"CDX_SANDBOX_AUTH_SECRET_MANUAL", "CUSTOM_SECRET", "API_TOKEN", "AWS_ACCESS_KEY_ID", "DB_PASSWORD", "LD_PRELOAD"} {
		// cfg sets both Auth and one denied Config.Env key.
		cfg := testConfig(t, "auth-deny", "ok")
		cfg.Auth = &AuthConfig{TargetAudience: "cdx-run-deny", MaxTokenLife: time.Minute, Secret: fakeTestSecret}
		cfg.Env = []string{key + "=" + canaryVal}
		// s and err record the rejected Start call; the env value must not be echoed.
		if s, err := Start(context.Background(), cfg); !errors.Is(err, ErrConfig) || strings.Contains(err.Error(), canaryVal) {
			if s != nil {
				_ = s.Stop()
			}
			t.Fatalf("key %s: Start = %v, want ErrConfig without value echo", key, err)
		}
	}
}

// TestAuthSecretRedactedFromErrorTail verifies that Start redacts the injected
// auth secret if a child prints it to stderr before exiting early.
func TestAuthSecretRedactedFromErrorTail(t *testing.T) {
	t.Parallel()
	// cfg runs fake dpm in auth-echo-fail mode so stderr echoes the env secret.
	cfg := testConfig(t, "auth-redact", "auth-echo-fail")
	cfg.Auth = &AuthConfig{TargetAudience: "cdx-run-redact-tail", MaxTokenLife: time.Minute, Secret: fakeTestSecret}
	// s and err capture the pre-ready failure with its sanitized log tail.
	s, err := Start(context.Background(), cfg)
	if s != nil {
		_ = s.Stop()
	}
	if !errors.Is(err, ErrExitedEarly) {
		t.Fatalf("Start = %v, want ErrExitedEarly", err)
	}
	// msg is the Start error text, which must redact the secret.
	if msg := err.Error(); strings.Contains(msg, string(fakeTestSecret)) || !strings.Contains(msg, "[redacted]") {
		t.Fatalf("error tail secret redaction failed: %s", msg)
	}
	assertTempEmpty(t, cfg)
}

// TestAuthRetryRebuildsConfigAndEnv verifies that Start's single retry tears
// down the first attempt and generates a fresh auth.conf for the retry.
func TestAuthRetryRebuildsConfigAndEnv(t *testing.T) {
	t.Parallel()
	// cfg starts in addr-in-use mode and switches to auth-inspect on retry.
	cfg := testConfig(t, "auth-retry", "addr-in-use")
	cfg.Auth = &AuthConfig{TargetAudience: "cdx-run-retry", MaxTokenLife: 2 * time.Minute, Secret: fakeTestSecret}
	// second holds the fresh port block allocated for the retry attempt.
	second := claimBlock(t)
	cfg.NextPorts = func() (Ports, error) { return second, nil }
	cfg.onRetry = func(c *Config) { switchMode(c, "auth-inspect") }

	// s is the sandbox started on the retry attempt.
	s := startOK(t, cfg)
	// b is the retry auth.conf body; err is a read failure, if any.
	if b, err := os.ReadFile(s.authPath); err != nil || !bytes.Contains(b, []byte(`target-audience = "cdx-run-retry"`)) {
		t.Fatalf("retry auth.conf check failed (err=%v):\n%s", err, b)
	}
	// ents is the TempDir listing, which must contain only the live retry work dir.
	if ents, err := os.ReadDir(cfg.TempDir); err != nil || len(ents) != 1 || filepath.Join(cfg.TempDir, ents[0].Name()) != s.work {
		t.Fatalf("TempDir entries = (%v, %v), want only %s", ents, err, s.work)
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	assertGone(t, cfg, s.Pid())
}

// TestWriteAuthConfigFileSanitizesPathError verifies that a chmod, write, or
// close failure wrapping *os.PathError does not echo a raw TempDir path
// (including control sequences) in the error text.
func TestWriteAuthConfigFileSanitizesPathError(t *testing.T) {
	t.Parallel()
	// rawPath is a TempDir-style path containing a CSI color sequence.
	rawPath := filepath.Join("/tmp/cdx-\x1b[31mleak", "auth.conf")
	// perr is the *os.PathError shape returned by File.Chmod, WriteString, or Close.
	perr := &os.PathError{Op: "chmod", Path: rawPath, Err: os.ErrPermission}
	// err is the wrapped, sanitized error callers must receive.
	err := authConfigError("write", perr)
	if !errors.Is(err, ErrConfig) {
		t.Fatalf("authConfigError = %v, want ErrConfig", err)
	}
	// msg is the rendered error text checked for unsanitized path bytes.
	if msg := err.Error(); strings.Contains(msg, rawPath) || strings.Contains(msg, "\x1b[31m") {
		t.Fatalf("auth config error leaked raw temp path: %q", msg)
	}
}

// secretForms lists encodings fmt has used for an HMAC secret: the raw
// string, space-separated decimal bytes from %d and from %s/%q badVerb
// dumps, and hexadecimal from %x on a byte slice.
func secretForms(secret []byte) []string {
	// dec is the decimal byte list fmt prints for a []byte under %d or %v.
	dec := make([]string, len(secret))
	for i, b := range secret {
		dec[i] = strconv.Itoa(int(b))
	}
	// hexForm is the continuous hex encoding fmt prints for a []byte under %x.
	hexForm := hex.EncodeToString(secret)
	return []string{string(secret), strings.Join(dec, " "), hexForm, strings.ToUpper(hexForm)}
}

// assertNoSecret fails if formatted contains secret in any encoding secretForms
// reports. The failure text does not include formatted, which may itself be
// the secret.
func assertNoSecret(t *testing.T, what, formatted string, secret []byte) {
	t.Helper()
	// form is one forbidden encoding of secret.
	for _, form := range secretForms(secret) {
		if form != "" && strings.Contains(formatted, form) {
			t.Fatalf("%s leaked an auth secret encoding", what)
		}
	}
}

// assertRedacted fails if formatted leaks secret or omits the redaction marker.
func assertRedacted(t *testing.T, what, formatted string, secret []byte) {
	t.Helper()
	assertNoSecret(t, what, formatted, secret)
	if !strings.Contains(formatted, "[redacted]") {
		t.Fatalf("%s = %s, want [redacted]", what, formatted)
	}
}

// formatVerbs are the fmt verbs that must not reveal an HMAC secret.
// %d is included because String is not consulted for it. %q is included
// because Sandbox leaked cmd.Env through that verb.
var formatVerbs = []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"}

// TestFormattingRedactsAuthSecret verifies that printing auth configuration
// or a started sandbox never shows the HMAC secret. AuthConfig implements
// fmt.Formatter, so every verb on the value and the pointer redacts.
// *Sandbox does too. A Sandbox value cannot grow a value-receiver formatter
// without copying its sync.Once, so Start also keeps the secret out of
// fields fmt can walk, and this test formats that value through reflect.
func TestFormattingRedactsAuthSecret(t *testing.T) {
	t.Parallel()
	// secret is the fake key every formatted value in this test must hide.
	secret := bytes.Clone(fakeTestSecret)
	// auth is the AuthConfig value and pointer under test.
	auth := AuthConfig{TargetAudience: "cdx-run-redact", MaxTokenLife: 2 * time.Minute, Secret: secret}
	// cfg is a Config whose exported Auth field still holds the key.
	cfg := Config{Name: "fmt", Auth: &auth}
	// Nil pointers must not panic. A value-receiver Format on a nil
	// *AuthConfig panics inside fmt, which prints "<nil>" instead.
	var nilAuth *AuthConfig
	var nilSandbox *Sandbox
	for _, verb := range formatVerbs {
		_ = fmt.Sprintf(verb, nilAuth)
		_ = fmt.Sprintf(verb, nilSandbox)
	}
	// Direct String and GoString calls stay redacted even though fmt
	// prefers Format when both are implemented.
	assertRedacted(t, "AuthConfig.String", auth.String(), secret)
	assertRedacted(t, "AuthConfig.GoString", auth.GoString(), secret)
	// verb is one fmt verb applied to each static value.
	for _, verb := range formatVerbs {
		assertRedacted(t, verb+" AuthConfig", fmt.Sprintf(verb, auth), secret)
		assertRedacted(t, verb+" *AuthConfig", fmt.Sprintf(verb, &auth), secret)
		// Config and *Config are clean when AuthConfig.Format redacts.
		// %d prints the Auth pointer as an integer, so it has no marker.
		formattedCfg := fmt.Sprintf(verb, cfg)
		formattedCfgPtr := fmt.Sprintf(verb, &cfg)
		assertNoSecret(t, verb+" Config", formattedCfg, secret)
		assertNoSecret(t, verb+" *Config", formattedCfgPtr, secret)
		if verb != "%d" {
			assertRedacted(t, verb+" Config", formattedCfg, secret)
			assertRedacted(t, verb+" *Config", formattedCfgPtr, secret)
		}
	}

	// poisoned still stores the secret in Auth and cmd.Env. Pointer
	// formatting must redact anyway. Value formatting of this struct is
	// not asserted: fmt would dump the fields, and copying Sandbox fails vet.
	poisoned := &Sandbox{
		cfg: Config{Name: "poison", Auth: &AuthConfig{TargetAudience: "cdx-run-redact", MaxTokenLife: time.Minute, Secret: bytes.Clone(secret)}},
		cmd: &exec.Cmd{Env: []string{"CDX_SANDBOX_AUTH_SECRET_TEST=" + string(secret)}},
		pid: 7,
	}
	assertRedacted(t, "*Sandbox.String", poisoned.String(), secret)
	assertRedacted(t, "*Sandbox.GoString", poisoned.GoString(), secret)
	for _, verb := range formatVerbs {
		assertRedacted(t, verb+" *Sandbox poisoned", fmt.Sprintf(verb, poisoned), secret)
	}

	// started is a live sandbox. Its secret must be absent from both the
	// pointer formatting and the value formatting.
	startedCfg := testConfig(t, "auth-fmt", "ok")
	startedCfg.Auth = &AuthConfig{TargetAudience: "cdx-run-fmt", MaxTokenLife: time.Minute, Secret: bytes.Clone(secret)}
	started := startOK(t, startedCfg)
	if started.cfg.Auth == nil || len(started.cfg.Auth.Secret) != 0 {
		t.Fatal("started sandbox stored Auth.Secret")
	}
	if started.authSecret == nil || !bytes.Equal(started.authSecret(), secret) {
		t.Fatal("started sandbox lost the auth secret needed for tail redaction")
	}
	if started.cmd == nil {
		t.Fatal("started sandbox has no command")
	}
	// kv is one retained child environment entry. None may hold the secret.
	for _, kv := range started.cmd.Env {
		if strings.Contains(kv, string(secret)) {
			t.Fatal("started sandbox kept the secret on cmd.Env")
		}
	}
	for _, verb := range formatVerbs {
		assertRedacted(t, verb+" *Sandbox", fmt.Sprintf(verb, started), secret)
	}
	// Stop before copying the value. A live Sandbox is still written by the
	// waiter goroutine (exitDesc), and fmt of the value reads every field.
	if err := started.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	for _, verb := range formatVerbs {
		// value is the Sandbox struct fmt sees for a non-pointer operand.
		// reflect hides the copy from copylocks; fmt still receives the value.
		value := reflect.ValueOf(started).Elem().Interface()
		assertNoSecret(t, verb+" Sandbox", fmt.Sprintf(verb, value), secret)
	}
}
