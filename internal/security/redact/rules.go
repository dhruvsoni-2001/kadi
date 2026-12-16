package redact

import (
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type source struct {
	text   string
	lower  string // the same length as text; only A to Z are changed
	config bool   // values are usually written without quotes
}

func newSource(name, text string) source {
	base := strings.ToLower(path.Base(strings.ReplaceAll(name, `\`, "/")))
	config := strings.HasPrefix(base, ".env") || strings.HasPrefix(base, "dockerfile") ||
		slices.Contains([]string{".env", ".yaml", ".yml", ".ini", ".toml", ".properties", ".conf", ".cfg", ".config", ".sh", ".bash", ".zsh"}, path.Ext(base))
	return source{text, lowerASCII(text), config}
}

// lowerASCII keeps every byte in its place, which strings.ToLower does not.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

type rule struct {
	name     string
	personal bool
	// find returns the start and end of each value to remove.
	find func(source) [][2]int
}

// Running a regular expression over a whole file is slow, so every rule first
// looks for something simple, such as "@", and only checks the text around it.

// positions returns where the hints are, in order. Hints are lower-case.
func positions(lower string, hints []string) []int {
	var found []int
	for _, h := range hints {
		for i := 0; ; i++ {
			next := strings.Index(lower[i:], h)
			if next < 0 {
				break
			}
			i += next
			found = append(found, i)
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

// last returns the last group of a match, or the whole match if the expression
// has no groups. If valid is set, it has to accept the value.
func last(text string, offset int, match []int, valid func(string) bool) [][2]int {
	start, end := offset+match[len(match)-2], offset+match[len(match)-1]
	if valid != nil && !valid(text[start:end]) {
		return nil
	}
	return [][2]int{{start, end}}
}

// startingWith finds expression where it starts with one of the hints and not
// in the middle of a word.
func startingWith(hints []string, expression string, valid func(string) bool) func(source) [][2]int {
	re := regexp.MustCompile(`^(?:` + expression + `)`)
	return func(src source) [][2]int {
		var found [][2]int
		done := 0
		for _, i := range positions(src.lower, hints) {
			if i < done || i > 0 && isWord(src.text[i-1]) {
				continue
			}
			if m := re.FindStringSubmatchIndex(src.text[i:]); m != nil {
				found = append(found, last(src.text, i, m, valid)...)
				done = i + m[1]
			}
		}
		return found
	}
}

// containing finds expression in any text that has the hint. It is the slower
// choice, for rare hints.
func containing(hint, expression string) func(source) [][2]int {
	re := regexp.MustCompile(expression)
	return func(src source) [][2]int {
		var found [][2]int
		if strings.Contains(src.lower, hint) {
			for _, m := range re.FindAllStringIndex(src.text, -1) {
				found = append(found, [2]int{m[0], m[1]})
			}
		}
		return found
	}
}

// inNumbers finds expression in runs of digits, spaces and dashes that have at
// least the given number of digits.
func inNumbers(digits int, expression string, valid func(string) bool) func(source) [][2]int {
	re := regexp.MustCompile(expression)
	return func(src source) [][2]int {
		var found [][2]int
		for i := 0; i < len(src.text); i++ {
			if !isDigit(src.text[i]) {
				continue
			}
			start, count := i, 0
			for ; i < len(src.text) && (isDigit(src.text[i]) || src.text[i] == ' ' || src.text[i] == '-'); i++ {
				if isDigit(src.text[i]) {
					count++
				}
			}
			if count < digits {
				continue
			}
			// One more character on each side shows whether the number is part of a word.
			from, to := max(start-1, 0), min(i+1, len(src.text))
			for _, m := range re.FindAllStringSubmatchIndex(src.text[from:to], -1) {
				found = append(found, last(src.text, from, m, valid)...)
			}
		}
		return found
	}
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isWord(c byte) bool {
	return isDigit(c) || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

// around returns the start and end of the text around i that only has word
// characters and the extra ones.
func around(text string, i int, extra string) (start, end int) {
	ok := func(c byte) bool { return isWord(c) || strings.IndexByte(extra, c) >= 0 }
	for start = i; start > 0 && ok(text[start-1]); start-- {
	}
	for end = i; end < len(text) && ok(text[end]); end++ {
	}
	return start, end
}

// Exact formats come first, because they give the most useful name.
var rules = []rule{
	{name: "private-key", find: containing("private key", `-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----(?:`+
		`[A-Za-z0-9+/=\s\\"',:.()-]{40,}?-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|`+
		`(?:(?:\s|\\n|\\r)*[A-Za-z0-9+/=]{40,})+)`)},
	{name: "aws-access-key", find: startingWith([]string{"akia", "asia"}, `(?:AKIA|ASIA)[A-Z0-9]{16}\b`, nil)},
	{name: "github-token", find: startingWith([]string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"},
		`gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{40,}`, nil)},
	{name: "gitlab-token", find: startingWith([]string{"glpat-"}, `glpat-[A-Za-z0-9_.-]{20,}`, nil)},
	{name: "slack-token", find: startingWith([]string{"xox", "xapp-"}, `(?:xox[abeoprs]|xapp)-[A-Za-z0-9-]{10,}`, nil)},
	{name: "slack-webhook", find: startingWith([]string{"https://hooks.slack.com/"},
		`https://hooks\.slack\.com/[A-Za-z0-9/_-]{20,}`, nil)},
	{name: "stripe-key", find: startingWith([]string{"sk_live_", "sk_test_", "rk_live_", "rk_test_", "whsec_"},
		`[sr]k_(?:live|test)_[A-Za-z0-9]{16,}|whsec_[A-Za-z0-9+/=]{16,}`, nil)},
	{name: "google-api-key", find: startingWith([]string{"aiza"}, `AIza[A-Za-z0-9_-]{35}`, nil)},
	{name: "ai-service-key", find: startingWith([]string{"sk-"}, `sk-[A-Za-z0-9_-]{32,}`, looksRandom)},
	{name: "npm-token", find: startingWith([]string{"npm_"}, `npm_[A-Za-z0-9]{36,}`, nil)},
	{name: "pypi-token", find: startingWith([]string{"pypi-"}, `pypi-[A-Za-z0-9_-]{50,}`, nil)},
	{name: "sendgrid-key", find: startingWith([]string{"sg."}, `SG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}`, nil)},
	{name: "jwt", find: containing("eyj", `\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]*`)},
	{name: "url-password", find: findURLPasswords},
	{name: "authorization", find: startingWith([]string{"bearer", "basic"},
		`(?i)(?:bearer|basic)\s+([A-Za-z0-9._~+/=-]{16,})`, looksRandom)},
	{name: "secret-value", find: findAssignments},

	{name: "email", personal: true, find: findEmails},
	{name: "payment-card", personal: true, find: inNumbers(13, `\b(?:\d[ -]?){12,18}\d\b`, isPaymentCard)},
	{name: "us-social-security-number", personal: true, find: inNumbers(9, `\b\d{3}-\d{2}-\d{4}\b`, isSocialSecurityNumber)},
	{name: "aadhaar-number", personal: true, find: inNumbers(12, `\b[2-9]\d{3}[ -]\d{4}[ -]\d{4}\b`, isAadhaar)},
	{name: "aadhaar-number", personal: true, find: startingWith([]string{"aadhaar", "aadhar"},
		`(?i)aadhaa?r\D{0,20}([2-9]\d{11})\b`, isAadhaar)},
	{name: "phone-number", personal: true, find: findPhoneNumbers},
}

var urlPassword = regexp.MustCompile("^://[^\\s:/@\"'`]*:([^\\s/\"'`]+)@")

func findURLPasswords(src source) [][2]int {
	var found [][2]int
	for _, i := range positions(src.lower, []string{"://"}) {
		if i == 0 || !isWord(src.text[i-1]) {
			continue
		}
		if m := urlPassword.FindStringSubmatchIndex(src.text[i:]); m != nil {
			found = append(found, last(src.text, i, m, isLiteral)...)
		}
	}
	return found
}

var email = regexp.MustCompile(`[A-Za-z0-9._%+-]+@(?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,}`)

func findEmails(src source) [][2]int {
	var found [][2]int
	for _, i := range positions(src.lower, []string{"@"}) {
		start, _ := around(src.text, i, ".%+-")
		_, end := around(src.text, i+1, ".-")
		if m := email.FindStringIndex(src.text[start:end]); m != nil {
			found = append(found, last(src.text, start, m, isPersonalEmail)...)
		}
	}
	return found
}

var phoneNumber = regexp.MustCompile(`^\+[1-9]\d{0,2}[ .-]?(?:\(\d{1,4}\)[ .-]?)?\d[\d .-]{5,14}\d\b`)

func findPhoneNumbers(src source) [][2]int {
	var found [][2]int
	for _, i := range positions(src.lower, []string{"+"}) {
		// Skip sums such as a+1234567890.
		if i+1 == len(src.text) || !isDigit(src.text[i+1]) ||
			i > 0 && (isWord(src.text[i-1]) || strings.IndexByte("+)]", src.text[i-1]) >= 0) {
			continue
		}
		if m := phoneNumber.FindStringIndex(src.text[i:min(i+40, len(src.text))]); m != nil {
			found = append(found, last(src.text, i, m, isPhoneNumber)...)
		}
	}
	return found
}

// secretWords are the lower-case parts of names that hold secrets.
var secretWords = []string{"passwd", "password", "passphrase", "pwd", "secret", "token", "credential",
	"apikey", "api_key", "api-key", "accesskey", "access_key", "access-key", "privatekey", "private_key", "private-key",
	"signingkey", "signing_key", "signing-key", "encryptionkey", "encryption_key", "encryption-key"}

var (
	// What follows the name in name = "value", name: "value", "name": "value",
	// name string = "value", name == "value" and similar.
	quotedValue = regexp.MustCompile("^[\"'`]?\\]?" + `(?:\s*:\s*[\w.*<>\[\]]+|[ \t]+[\w.*\[\]]+)?\s*(?::=|=>|[=!]==?|[:=])\s*` +
		`(?:"((?:[^"\\\n]|\\.)+)"|'((?:[^'\\\n]|\\.)+)'|` + "`([^`\n]+)`)")

	// What comes before and after the name in NAME=value or name: value, when
	// that is the whole line.
	plainStart = regexp.MustCompile(`(?i)^[ \t]*(?:-[ \t]+)?(?:(?:export|env|arg|set)[ \t]+)?["']?$`)
	plainValue = regexp.MustCompile(`^["']?([ \t]*[:=][ \t]*)([^\s"'#][^\r\n]*?)(?:[ \t]+#[^\r\n]*)?[ \t]*\r?$`)

	passwordName = regexp.MustCompile(`(?i)(?:passw(?:or)?d|passphrase|pwd)[\d_-]*$`)
	secretEnding = regexp.MustCompile(`(?i)(?:secret|credential)s?[\d_-]*$`)
	keyEnding    = regexp.MustCompile(`(?i)(?:token|keys?)[\d_-]*$`) // "tokens" is usually a count
	upperName    = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
)

func findAssignments(src source) [][2]int {
	var found [][2]int
	text := src.text
	lineStart, end := 0, 0
	for _, i := range positions(src.lower, secretWords) {
		if i < end {
			continue // in the same name as the last one
		}
		lineStart += strings.LastIndexByte(text[lineStart:i], '\n') + 1
		var start int
		start, end = around(text, i, ".-")
		name := text[start:end]

		if m := quotedValue.FindStringSubmatchIndex(text[end:]); m != nil {
			for group := 2; group < len(m); group += 2 {
				if m[group] >= 0 && isSecretValue(name, text[end+m[group]:end+m[group+1]]) {
					found = append(found, [2]int{end + m[group], end + m[group+1]})
				}
			}
		}

		// Outside configuration files, only NAME=value is clear enough. Text such as
		// "password: string" is code.
		if !src.config && !(upperName.MatchString(name) && strings.HasPrefix(text[end:], "=")) {
			continue
		}
		if !plainStart.MatchString(text[lineStart:start]) {
			continue
		}
		line, _, _ := strings.Cut(text[end:], "\n")
		if m := plainValue.FindStringSubmatchIndex(line); m != nil && isSecretValue(name, line[m[4]:m[5]]) {
			found = append(found, [2]int{end + m[4], end + m[5]})
		}
	}
	return found
}

func isSecretValue(name, value string) bool {
	switch {
	case !isLiteral(value):
		return false
	case passwordName.MatchString(name):
		return len(value) >= 3 && !slices.Contains([]string{"true", "false", "null", "none", "nil"}, strings.ToLower(value))
	case secretEnding.MatchString(name):
		return len(value) >= 8
	case keyEnding.MatchString(name):
		return len(value) >= 8 && !strings.ContainsAny(value, " \t")
	default: // such as tokenType, secretName or maxTokens
		return looksRandom(value)
	}
}

// reference matches a value that only points to the real one, such as $PASSWORD,
// ${PASSWORD}, $(cat file), {{ .Pass }}, %PASSWORD%, %s, <password> or
// process.env.PASSWORD. It has to match the whole value: $ecret-1 is a password,
// and ${PASSWORD:-abc} contains one.
var reference = regexp.MustCompile(`^(?:\$[A-Za-z_][A-Za-z0-9_]*|\$\{[A-Za-z0-9_.]+\}|\$\([^)]*\)|\$?\{\{[^}]*\}\}|` +
	`%[A-Za-z_][A-Za-z0-9_]*%|%[sdvq]|<[^<>]*>|process\.env\.\w+|os\.(?:environ|getenv|Getenv)\b.*)$`)

func isLiteral(value string) bool {
	return !reference.MatchString(value)
}

// looksRandom reports whether value looks generated rather than written.
func looksRandom(value string) bool {
	if len(value) < 16 || strings.ContainsAny(value, " \t(){}") || !strings.ContainsFunc(value, unicode.IsDigit) ||
		!strings.ContainsFunc(value, unicode.IsLetter) {
		return false
	}
	counts := map[rune]int{}
	total := 0
	for _, r := range value {
		counts[r]++
		total++
	}
	entropy := 0.0 // in bits per character
	for _, n := range counts {
		p := float64(n) / float64(total)
		entropy -= p * math.Log2(p)
	}
	return entropy >= 3
}

// moduleVersion matches the end of package@v1.2.3-name.txt.
var moduleVersion = regexp.MustCompile(`^v\d+\.\d+\.`)

func isPersonalEmail(address string) bool {
	user, domain, _ := strings.Cut(strings.ToLower(address), "@")
	if user == "git" || strings.Contains(user, "noreply") || strings.Contains(user, "no-reply") || strings.Contains(domain, "noreply") {
		return false
	}
	if moduleVersion.MatchString(domain) {
		return false
	}
	// Reserved for documentation and tests.
	for _, d := range []string{"example.com", "example.org", "example.net"} {
		if domain == d || strings.HasSuffix(domain, "."+d) {
			return false
		}
	}
	last := domain[strings.LastIndex(domain, ".")+1:]
	return !slices.Contains([]string{
		"example", "test", "invalid", "localhost", "local",
		"png", "jpg", "jpeg", "gif", "svg", "webp", "js", "ts", "css", // logo@2x.png
	}, last)
}

func digits(s string) []int {
	var d []int
	for _, r := range s {
		if r >= '0' && r <= '9' {
			d = append(d, int(r-'0'))
		}
	}
	return d
}

func isPaymentCard(s string) bool {
	d := digits(s)
	n := len(d)
	if n > 16 && n == len(s) {
		return false // more likely a 64-bit integer
	}
	first2, first4 := d[0]*10+d[1], d[0]*1000+d[1]*100+d[2]*10+d[3]
	known := d[0] == 4 && (n == 13 || n == 16 || n == 19) ||
		n == 16 && (first2 >= 51 && first2 <= 55 || first4 >= 2221 && first4 <= 2720) ||
		n == 15 && (first2 == 34 || first2 == 37) ||
		n >= 16 && (first2 == 35 || first2 == 60 || first2 == 62 || first2 == 64 || first2 == 65 || first2 == 81)
	if !known {
		return false
	}
	// Luhn checksum.
	sum := 0
	for i, x := range d {
		if (n-i)%2 == 0 {
			if x *= 2; x > 9 {
				x -= 9
			}
		}
		sum += x
	}
	return sum%10 == 0
}

func isSocialSecurityNumber(s string) bool {
	area, group, serial := s[:3], s[4:6], s[7:]
	return area != "000" && area != "666" && area[0] != '9' && group != "00" && serial != "0000"
}

func isPhoneNumber(s string) bool {
	n := len(digits(s))
	return n >= 8 && n <= 15
}

// isAadhaar checks the Verhoeff checksum that Aadhaar numbers end with.
func isAadhaar(s string) bool {
	multiply := [10][10]int{
		{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, {1, 2, 3, 4, 0, 6, 7, 8, 9, 5}, {2, 3, 4, 0, 1, 7, 8, 9, 5, 6},
		{3, 4, 0, 1, 2, 8, 9, 5, 6, 7}, {4, 0, 1, 2, 3, 9, 5, 6, 7, 8}, {5, 9, 8, 7, 6, 0, 4, 3, 2, 1},
		{6, 5, 9, 8, 7, 1, 0, 4, 3, 2}, {7, 6, 5, 9, 8, 2, 1, 0, 4, 3}, {8, 7, 6, 5, 9, 3, 2, 1, 0, 4},
		{9, 8, 7, 6, 5, 4, 3, 2, 1, 0},
	}
	permute := [8][10]int{
		{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, {1, 5, 7, 6, 2, 8, 3, 0, 9, 4}, {5, 8, 0, 3, 7, 9, 6, 1, 4, 2},
		{8, 9, 1, 6, 0, 4, 3, 5, 2, 7}, {9, 4, 5, 3, 1, 2, 6, 8, 7, 0}, {4, 2, 8, 6, 5, 7, 3, 9, 0, 1},
		{2, 7, 9, 3, 8, 0, 6, 4, 1, 5}, {7, 0, 4, 6, 9, 1, 3, 2, 5, 8},
	}
	d := digits(s)
	check := 0
	for i := range d {
		check = multiply[check][permute[i%8][d[len(d)-1-i]]]
	}
	return len(d) == 12 && check == 0
}
