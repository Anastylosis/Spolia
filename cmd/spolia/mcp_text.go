package main

import (
	"fmt"
	"net/url"
	"regexp"
	"runtime"
	"strings"
)

var (
	urlLogin = regexp.MustCompile(`://[^\s/"]*@`)
	urlQuery = regexp.MustCompile(`(://[^\s"?#]*)[?#][^\s"]*`)
	// hiddenRunes change what a person sees without being seen: controls, marks
	// that turn the direction of text, characters without width, and tags.
	// Joiners stay, since some scripts and emoji need them.
	hiddenRunes = regexp.MustCompile(`[\x{00}-\x{1F}\x{7F}-\x{9F}\x{AD}\x{034F}\x{061C}\x{115F}\x{1160}\x{17B4}\x{17B5}\x{180E}\x{200B}\x{200E}\x{200F}\x{2028}-\x{202E}\x{2060}-\x{206F}\x{2800}\x{3164}\x{FEFF}\x{FFA0}\x{FFF9}-\x{FFFB}\x{1D173}-\x{1D17A}\x{E0000}-\x{E0FFF}]`)
)

// text is s without secrets, signed links' tokens and the person's home
// folder, cut to a bounded length.
func (m *mcpServer) text(s string, most int) string {
	s = urlQuery.ReplaceAllString(urlLogin.ReplaceAllString(m.clean(s), "://"), "$1")
	return clip(s, most)
}

// clean is text for values whose links must stay usable.
func (m *mcpServer) clean(s string) string {
	m.hideMu.RLock()
	for _, x := range m.hide {
		s = strings.ReplaceAll(s, x, "[hidden]")
	}
	for _, re := range m.hideRe {
		s = re.ReplaceAllString(s, "${1}[hidden]${2}")
	}
	m.hideMu.RUnlock()
	if len(m.home) > 1 {
		s = strings.ReplaceAll(s, m.home, "~")
	}
	return hiddenRunes.ReplaceAllStringFunc(s, func(c string) string {
		if strings.ContainsAny(c, "\n\r\t") {
			return " "
		}
		return fmt.Sprintf("[U+%04X]", []rune(c)[0])
	})
}

func clip(s string, most int) string {
	r := []rune(strings.ToValidUTF8(s, "\uFFFD"))
	if len(r) <= most {
		return string(r)
	}
	return string(r[:most]) + "…"
}

// openKeys are the parts of a query that supported sites use to name a page.
// Any other value is hidden until someone decides that it cannot be a password.
var (
	openKeys     = map[string]bool{"action": true, "id": true, "o": true, "page": true}
	openValue    = regexp.MustCompile(`^[A-Za-z0-9_-]{0,64}$`)
	openFragment = regexp.MustCompile(`^post-\d+$`)
)

// maskURL hides what may be a password in a link the person or an AI gave.
func maskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "[a link that cannot be read]"
	}
	base, _, _ := strings.Cut(raw, "#")
	base, query, asked := strings.Cut(base, "?")
	out := urlLogin.ReplaceAllString(base, "://")
	if asked && query != "" {
		parts := strings.Split(query, "&")
		for i, p := range parts {
			k, v, ok := strings.Cut(p, "=")
			open := openKeys[strings.ToLower(k)] && openValue.MatchString(v)
			if !open && (v != "" || !ok && p != "") {
				if parts[i] = "[hidden]"; ok {
					parts[i] = k + "=[hidden]"
				}
			}
		}
		out += "?" + strings.Join(parts, "&")
	}
	if u.Fragment != "" {
		if openFragment.MatchString(u.Fragment) {
			out += "#" + u.Fragment
		} else {
			out += "#[hidden]"
		}
	}
	return out
}

// shownURL is a link the person or an AI gave, as answers name it.
func (m *mcpServer) shownURL(raw string) string { return clip(m.clean(maskURL(raw)), 2000) }

// foundURL is a link found on a page. What it carries was published there.
func (m *mcpServer) foundURL(raw string) string {
	return clip(m.clean(urlLogin.ReplaceAllString(raw, "://")), 2*mcpText)
}

var plainArg = regexp.MustCompile(`^[A-Za-z0-9:/?&=._~#+,@% -]+$`)

// quoteArg writes an argument for a shell, or reports that it holds something
// a shell could take for more than text.
func quoteArg(s string) (string, bool) {
	if !plainArg.MatchString(s) {
		return "", false
	}
	if runtime.GOOS == "windows" {
		if strings.Contains(s, "%") { // cmd would read %CD% as a variable
			return "", false
		}
		return `"` + s + `"`, true
	}
	return "'" + s + "'", true
}

// command is a spolia command that does here what the person can do in a
// terminal, with the state this server uses; "" when it cannot be written out.
func (m *mcpServer) command(words string, args ...string) string {
	b := strings.Builder{}
	b.WriteString("spolia " + words)
	if m.stateFlag != "" {
		p := strings.ReplaceAll(m.stateFlag, `\`, "/")
		if runtime.GOOS != "windows" {
			p = m.stateFlag
		}
		if home := strings.ReplaceAll(m.home, `\`, "/"); len(home) > 1 && strings.HasPrefix(p, home+"/") {
			p = "~" + p[len(home):]
		}
		args = append([]string{"--state=" + p}, args...)
	}
	for _, a := range args {
		q, ok := quoteArg(a)
		if !ok || strings.Contains(a, "://") && maskURL(a) != a {
			return ""
		}
		b.WriteString(" " + q)
	}
	if out := b.String(); m.clean(out) == out {
		return out
	}
	return ""
}
