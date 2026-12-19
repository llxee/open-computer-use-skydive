package agentbackend

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRedactStringPatternsAndSecrets(t *testing.T) {
	secret := "super-secret-value"
	in := strings.Join([]string{
		"value=" + secret,
		"Authorization: Bearer abcdef123456",
		"key sk-abcdefghijklmnop",
		"api_key=plainkey123",
		"password: hunter2",
		"token=xyz987",
	}, "; ")
	out := RedactString(in, secret, "super")
	for _, leaked := range []string{secret, "abcdef123456", "sk-abcdefghijklmnop", "plainkey123", "hunter2", "xyz987"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("redaction leaked %q in %q", leaked, out)
		}
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("redaction did not add placeholder: %q", out)
	}

	if got := RedactError(nil, secret); got != "" {
		t.Fatalf("RedactError(nil) = %q", got)
	}
	if got := RedactError(errors.New("bad "+secret), secret); strings.Contains(got, secret) || !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("RedactError = %q", got)
	}

	r := NewRedactor("first-secret")
	r.Add("second-secret")
	r.Add("")
	if got := r.Redact("a first-secret b second-secret"); strings.Contains(got, "first-secret") || strings.Contains(got, "second-secret") {
		t.Fatalf("Redactor leaked secrets: %q", got)
	}
	if got := r.RedactError(errors.New("token=abc and second-secret")); strings.Contains(got, "second-secret") || strings.Contains(got, "abc") {
		t.Fatalf("Redactor.RedactError leaked: %q", got)
	}
}

func TestBoundTextAndUTF8(t *testing.T) {
	in := "a\nb\tc\x00d" + strings.Repeat("界", 10)
	out := BoundText(in, 10)
	if utf8.RuneCountInString(out) > 10 {
		t.Fatalf("bounded length = %d, want <= 10: %q", utf8.RuneCountInString(out), out)
	}
	if !utf8.ValidString(out) {
		t.Fatalf("bounded text is not valid UTF-8: %q", out)
	}
	if strings.ContainsAny(out, "\n\t\x00") {
		t.Fatalf("bounded text kept control characters: %q", out)
	}
	if got := BoundText("abcdef", 0); got != "" {
		t.Fatalf("BoundText max=0 = %q", got)
	}
	if got := BoundText("abcdef", 3); got != "abc" {
		t.Fatalf("BoundText max=3 = %q", got)
	}
	long := strings.Repeat("secret-", 100) + "x"
	red := RedactAndBound(long, 20, "secret-")
	if utf8.RuneCountInString(red) > 20 || strings.Contains(red, "secret-") {
		t.Fatalf("RedactAndBound result = %q", red)
	}
}

func TestSecretAndModelConfigCredentialResolution(t *testing.T) {
	secret := Secret("local-credential-123")
	if secret.String() != "[REDACTED]" {
		t.Fatalf("Secret.String = %q", secret.String())
	}
	if strings.Contains(secret.GoString(), "local-credential-123") || !strings.Contains(secret.GoString(), "[REDACTED]") {
		t.Fatalf("Secret.GoString leaked: %q", secret.GoString())
	}
	raw, err := json.Marshal(ModelConfig{
		Provider:   "fake",
		Model:      "m",
		Credential: secret,
	})
	if err != nil {
		t.Fatalf("marshal ModelConfig: %v", err)
	}
	if strings.Contains(string(raw), "local-credential-123") {
		t.Fatalf("ModelConfig JSON leaked credential: %s", raw)
	}
	if Secret("").String() != "" {
		t.Fatal("empty Secret.String should be empty")
	}
	var decoded Secret
	if err := json.Unmarshal([]byte(`"decoded-value"`), &decoded); err != nil || decoded.Reveal() != "decoded-value" {
		t.Fatalf("Secret.UnmarshalJSON = %q, %v", decoded.Reveal(), err)
	}
	if err := json.Unmarshal([]byte(`"[REDACTED]"`), &decoded); err != nil || !decoded.IsEmpty() {
		t.Fatalf("Secret.UnmarshalJSON placeholder = %q, %v", decoded.Reveal(), err)
	}

	envCalls := 0
	getenv := func(key string) (string, bool) {
		envCalls++
		switch key {
		case DefaultCredentialEnv:
			return "env-generic", true
		case "OPENAI_API_KEY":
			return "env-openai", true
		case "CUSTOM_KEY":
			return " env-custom ", true
		default:
			return "", false
		}
	}
	// Local config wins over env.
	cfg := ModelConfig{Provider: "openai", Model: "m", Credential: secret}
	got, err := cfg.ResolveCredential(getenv)
	if err != nil || got.Reveal() != "local-credential-123" {
		t.Fatalf("local credential = %q, %v", got.Reveal(), err)
	}
	// Provider default env.
	cfg = ModelConfig{Provider: "openai", Model: "m"}
	got, err = cfg.ResolveCredential(getenv)
	if err != nil || got.Reveal() != "env-openai" {
		t.Fatalf("provider env credential = %q, %v", got.Reveal(), err)
	}
	// Explicit env name and trimming.
	cfg = ModelConfig{Provider: "custom", Model: "m", CredentialEnv: "CUSTOM_KEY"}
	got, err = cfg.ResolveCredential(getenv)
	if err != nil || got.Reveal() != "env-custom" {
		t.Fatalf("explicit env credential = %q, %v", got.Reveal(), err)
	}
	// Missing credential reports a sanitized error.
	cfg = ModelConfig{Provider: "custom", Model: "m"}
	_, err = cfg.ResolveCredential(func(string) (string, bool) { return "", false })
	if !errors.Is(err, ErrCredentialMissing) {
		t.Fatalf("missing credential error = %v", err)
	}
	if strings.Contains(err.Error(), "env-") {
		t.Fatalf("missing credential error leaked secret: %v", err)
	}
	if envCalls == 0 {
		t.Fatal("fake env lookup was not used")
	}

	// Nil getenv falls back to os.LookupEnv.
	t.Setenv(DefaultCredentialEnv, "real-env-value")
	cfg = ModelConfig{Provider: "other", Model: "m"}
	got, err = cfg.ResolveCredential(nil)
	if err != nil || got.Reveal() != "real-env-value" {
		t.Fatalf("os env credential = %q, %v", got.Reveal(), err)
	}
	if cfg.EffectiveDisplayName() != "other/m" {
		t.Fatalf("EffectiveDisplayName = %q", cfg.EffectiveDisplayName())
	}
	if (ModelConfig{}).IsConfigured() {
		t.Fatal("empty ModelConfig reported configured")
	}
}
