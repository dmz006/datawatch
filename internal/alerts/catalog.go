package alerts

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	codeNameRe        = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	codePlaceholderRe = regexp.MustCompile(`%(\d+)\$s`)

	codesMu sync.RWMutex
	codes   = map[string]*Code{}
)

type Code struct {
	name     string
	title    string
	body     string
	argNames []string
	prompt   bool
}

var External = NewCode("external", "%1$s", "%2$s", "title", "body")

func validateCode(name, title, body string, argNames []string) error {
	if !codeNameRe.MatchString(name) {
		return fmt.Errorf("alert code %q is not lower snake case", name)
	}
	if strings.HasSuffix(name, "_title") || strings.HasSuffix(name, "_body") {
		return fmt.Errorf("alert code %q ends in _title or _body, which its locale keys use", name)
	}
	if title == "" {
		return fmt.Errorf("alert code %q has an empty title", name)
	}
	if _, dup := codes[name]; dup {
		return fmt.Errorf("alert code %q is registered twice", name)
	}
	seen := map[int]bool{}
	for _, text := range []string{title, body} {
		if strings.Count(text, "%") != strings.Count(text, "$s") {
			return fmt.Errorf("alert code %q: the text %q holds a bare %%", name, text)
		}
		for _, m := range codePlaceholderRe.FindAllStringSubmatch(text, -1) {
			n, _ := strconv.Atoi(m[1])
			seen[n] = true
		}
		if strings.Count(text, "%") != len(codePlaceholderRe.FindAllString(text, -1)) {
			return fmt.Errorf("alert code %q: the text %q holds a placeholder that is not %%N$s", name, text)
		}
	}
	if len(seen) != len(argNames) {
		return fmt.Errorf("alert code %q: the texts do not use exactly %%1$s to %%%d$s", name, len(argNames))
	}
	for i := 1; i <= len(argNames); i++ {
		if !seen[i] {
			return fmt.Errorf("alert code %q: the texts lack %%%d$s", name, i)
		}
	}
	return nil
}

func NewCode(name, title, body string, argNames ...string) *Code {
	codesMu.Lock()
	defer codesMu.Unlock()
	if err := validateCode(name, title, body, argNames); err != nil {
		panic(err.Error())
	}
	c := &Code{name: name, title: title, body: body, argNames: append([]string{}, argNames...)}
	codes[name] = c
	return c
}

func (c *Code) AsPrompt() *Code {
	c.prompt = true
	return c
}

func (c *Code) Name() string       { return c.name }
func (c *Code) Title() string      { return c.title }
func (c *Code) Body() string       { return c.body }
func (c *Code) IsPrompt() bool     { return c.prompt }
func (c *Code) ArgNames() []string { return append([]string{}, c.argNames...) }
func (c *Code) checkedArgs(args []string) []string {
	if len(args) != len(c.argNames) {
		panic(fmt.Sprintf("alert code %q takes %d args, got %d", c.name, len(c.argNames), len(args)))
	}
	return append([]string{}, args...)
}

func Registered() []*Code {
	codesMu.RLock()
	defer codesMu.RUnlock()
	out := make([]*Code, 0, len(codes))
	for _, c := range codes {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func lookupCode(name string) (*Code, bool) {
	codesMu.RLock()
	defer codesMu.RUnlock()
	c, ok := codes[name]
	return c, ok
}

func (c *Code) render(args []string) (string, string) {
	fill := func(text string) string {
		return codePlaceholderRe.ReplaceAllStringFunc(text, func(p string) string {
			n, _ := strconv.Atoi(codePlaceholderRe.FindStringSubmatch(p)[1])
			return args[n-1]
		})
	}
	return fill(c.title), fill(c.body)
}

func Render(code string, args []string) (title, body string, ok bool) {
	c, found := lookupCode(code)
	if !found || len(args) != len(c.argNames) {
		return "", "", false
	}
	title, body = c.render(args)
	return title, body, true
}

func ParseLevel(word string) Level {
	switch Level(word) {
	case LevelWarn, LevelError:
		return Level(word)
	}
	return LevelInfo
}

type Notice struct {
	code  *Code
	level Level
	args  []string
}

type Sink func(Notice) string

func (c *Code) Notice(level Level, args ...string) Notice {
	return Notice{code: c, level: level, args: c.checkedArgs(args)}
}

func ExternalNotice(level Level, title, body string) Notice {
	return External.Notice(level, title, body)
}

func (n Notice) Code() string {
	if n.code == nil {
		return ""
	}
	return n.code.name
}

func (n Notice) Level() Level   { return n.level }
func (n Notice) Args() []string { return append([]string{}, n.args...) }

func (n Notice) Text() (title, body string) {
	if n.code == nil {
		return "", ""
	}
	return n.code.render(n.args)
}
