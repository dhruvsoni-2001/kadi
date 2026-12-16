package redact

import (
	"reflect"
	"strings"
	"testing"
)

// Fake values are built in pieces so that secret scanners don't report this file.
var (
	mixed  = strings.Repeat("a1B2c3D4", 8)
	pem    = "-----BEGIN RSA " + "PRIVATE KEY-----\n" + mixed + "\n" + mixed + "\n-----END RSA " + "PRIVATE KEY-----"
	github = "ghp" + "_" + mixed[:36]
)

func TestSecretsAreRemoved(t *testing.T) {
	for _, tt := range []struct {
		name, path, before, secret, after, rule string
	}{
		{"private key", "a.go", "k := `", pem, "`", "private-key"},
		{"private key on one line", "a.json", `{"k": "`, strings.ReplaceAll(pem, "\n", `\n`), `"}`, "private-key"},
		{"private key cut short", "a.txt", "", "-----BEGIN " + "PRIVATE KEY-----\n" + mixed, "\nend", "private-key"},
		{"aws", "a.go", "id ", "AKIA" + "ABCDEFGH12345678", " x", "aws-access-key"},
		{"github", "a.md", "use ", github, ".", "github-token"},
		{"gitlab", "a.md", "use ", "glpat" + "-" + mixed[:20], " x", "gitlab-token"},
		{"slack", "a.md", "use ", "xoxb" + "-1234567890-abcdef", " x", "slack-token"},
		{"slack webhook", "a.md", "", "https://hooks.slack" + ".com/services/T000/B000/" + mixed[:20], " x", "slack-webhook"},
		{"stripe", "a.md", "", "sk" + "_live_" + mixed[:24], " x", "stripe-key"},
		{"google", "a.md", "", "AIza" + mixed[:35], " x", "google-api-key"},
		{"ai service", "a.md", "", "sk" + "-ant-" + mixed[:40], " x", "ai-service-key"},
		{"npm", "a.md", "", "npm" + "_" + mixed[:36], " x", "npm-token"},
		{"jwt", "a.md", "", "eyJ" + mixed[:12] + ".eyJ" + mixed[:12] + "." + mixed[:20], " x", "jwt"},
		{"url password", "a.go", `"postgres://app:`, "p@ss:w0rd", `@db:5432/x"`, "url-password"},
		{"bearer", "a.sh", `-H "Authorization: Bearer `, mixed[:24], `"`, "authorization"},

		{"go string", "a.go", `const dbPassword = "`, "hunter2", `"`, "secret-value"},
		{"typed go string", "a.go", `var password string = "`, "hunter2", `"`, "secret-value"},
		{"typescript", "a.ts", `const password: string = '`, "hunter2", `'`, "secret-value"},
		{"json", "a.json", `{"client_secret": "`, "abcd-efgh", `"}`, "secret-value"},
		{"python map", "a.py", `config["api_key"] = "`, "abcdefgh", `"`, "secret-value"},
		{"comparison", "a.js", `if (password === "`, "hunter2", `") {`, "secret-value"},
		{"escaped quote", "a.go", `password := "`, `ab\"cd`, `"`, "secret-value"},
		{"starts with a dollar", "a.go", `password := "`, `$ecret-1`, `"`, "secret-value"},
		{"default inside a reference", ".env", "PASSWORD=", "${PASS:-hunter2}", "\n", "secret-value"},
		{"env file", ".env.local", "A=1\nDB_PASSWORD=", "hunter2", "\nB=2", "secret-value"},
		{"env file with windows lines", ".env", "DB_PASSWORD=", "hunter2", "\r\nB=2", "secret-value"},
		{"yaml", "a.yml", "db:\n  password: ", "correct horse", " # old\n", "secret-value"},
		{"dockerfile", "Dockerfile", "ENV API_TOKEN=", "abcdefgh", "\n", "secret-value"},
		{"env line in documentation", "a.md", "Run:\nexport API_KEY=", "abcdefgh", "\n", "secret-value"},

		{"after letters that change length in lower case", "a.go", "ȺȺȺİİ password = \"", "hunter2", `"`, "secret-value"},
		{"several secret words in one name", "a.go", `tokenSecretPassword := "`, "hunter2", `"`, "secret-value"},

		{"email", "a.md", "mail ", "asha@kadi-test.io", ".", "email"},
		{"card", "a.md", "card ", "4111 1111 1111 1111", ".", "payment-card"},
		{"us social security", "a.md", "ssn ", "123-45-6789", ".", "us-social-security-number"},
		{"aadhaar", "a.md", "id ", "2345 6789 0124", ".", "aadhaar-number"},
		{"aadhaar without spaces", "a.md", "Aadhaar no. ", "234567890124", ".", "aadhaar-number"},
		{"phone", "a.md", "call ", "+91 98765 43210", ".", "phone-number"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, findings := Text(tt.path, tt.before+tt.secret+tt.after, Options{})
			want := tt.before + "[REDACTED:" + tt.rule + ":1]" + strings.Repeat("\n", strings.Count(tt.secret, "\n")) + tt.after
			if got != want {
				t.Errorf("\n got %q\nwant %q", got, want)
			}
			line := 1 + strings.Count(tt.before, "\n")
			if !reflect.DeepEqual(findings, []Finding{{tt.rule, line}}) {
				t.Errorf("findings = %v", findings)
			}
			if again, more := Text(tt.path, got, Options{}); again != got || len(more) != 0 {
				t.Errorf("a second pass changed the text to %q", again)
			}
		})
	}
}

func TestOrdinaryTextIsKept(t *testing.T) {
	for _, tt := range []struct{ path, text string }{
		{"a.go", `password := os.Getenv("DB_PASSWORD")`},
		{"a.go", `func checkPassword(password string, token Token) error {`},
		{"a.ts", "interface Login {\n  password: string\n  token: Token\n}"},
		{"a.ts", `const tokenType = "bearer", secretName = "my-app-secret"`},
		{"a.ts", "label = { tokens: '${tokens} of ${limit} tokens', apiKey: 'The key for your account' }"},
		{"a.sh", `MIN_TOKENS="${LIMIT_TOKENS:-50}"`},
		{"a.py", "token = get_token()\nif password == other:"},
		{"a.yml", "password: ${DB_PASSWORD}\ntoken: {{ .Values.token }}\nsecretName: app-tls\nmax_tokens: 4096"},
		{".env", "PASSWORD=\nTOKEN=$(cat token.txt)\nAPI_KEY=<your key>\nUSE_PASSWORD=false"},
		{"a.go", `url := "http://localhost:8080/a@b"`},
		{"a.go", `fmt.Sprintf("postgres://%s:%s@%s/db", user, pass, host)`},
		{"a.md", "git@github.com:a/b.git, x@example.com, logo@2x.png, 1+noreply@users.noreply.github.com"},
		{"a.go", "x := 4111111111111112 + 1234567890123; id := \"2345 6789 0123\"; n := a+1234567890"},
		{"a.go", "n := -6011544915663598137; m := 4503601774854144000"},
		{"a.md", "golang.org/toolchain@v0.0.1-go1.999.openbsd-386.txt"},
		{"a.md", "Dates 2026-12-16, version 1.2.3, range 100-20-3000000, hash " + strings.Repeat("ab12", 10)},
	} {
		if got, findings := Text(tt.path, tt.text, Options{}); got != tt.text || findings != nil {
			t.Errorf("%s:\n got %q\nwant %q", tt.path, got, tt.text)
		}
	}
}

func TestPersonalDataCanBeKept(t *testing.T) {
	text := "asha@kadi-test.io " + github
	got, _ := Text("a.md", text, Options{KeepPersonalData: true})
	if want := "asha@kadi-test.io [REDACTED:github-token:1]"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSameValueGetsSameNumber(t *testing.T) {
	got, findings := Text("a.go", "a(password=\"one\")\nb(password=\"two\")\nc(password=\"one\")", Options{})
	want := "a(password=\"[REDACTED:secret-value:1]\")\nb(password=\"[REDACTED:secret-value:2]\")\nc(password=\"[REDACTED:secret-value:1]\")"
	if got != want {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
	if want := []Finding{{"secret-value", 1}, {"secret-value", 2}, {"secret-value", 3}}; !reflect.DeepEqual(findings, want) {
		t.Errorf("findings = %v, want %v", findings, want)
	}
}

func TestOverlappingMatchesLeaveNothing(t *testing.T) {
	// The assignment covers more than the token inside it.
	got, findings := Text("a.go", `secret = "prefix `+github+` suffix"`, Options{})
	if want := `secret = "[REDACTED:github-token:1]"`; got != want || len(findings) != 1 {
		t.Errorf("got %q with %v, want %q", got, findings, want)
	}
}

func FuzzText(f *testing.F) {
	f.Add("a.env", "PASSWORD=abc\n"+pem+" +91 98765 43210")
	f.Add("a.go", `token := "`+github+`"`)
	f.Fuzz(func(t *testing.T, path, text string) {
		got, findings := Text(path, text, Options{})
		if strings.Count(got, "\n") != strings.Count(text, "\n") {
			t.Errorf("the number of lines changed in %q", text)
		}
		if len(findings) == 0 && got != text {
			t.Errorf("text changed without a finding: %q", text)
		}
	})
}

func BenchmarkText(b *testing.B) {
	code := strings.Repeat("func handle(w http.ResponseWriter, token string) error {\n\treturn check(w, token, 12345)\n}\n", 1000)
	b.SetBytes(int64(len(code)))
	for b.Loop() {
		Text("a.go", code, Options{})
	}
}
