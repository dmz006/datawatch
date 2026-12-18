package server

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var replyCodeNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

var replyPlaceholderRe = regexp.MustCompile(`%(\d+)\$s`)

var replyCodes = map[string]*replyCode{}

type replyCode struct {
	name     string
	english  string
	argNames []string
	failed   bool
}

func validateReplyCode(name, english string, argNames []string) error {
	if !replyCodeNameRe.MatchString(name) {
		return fmt.Errorf("reply code %q is not lower snake case", name)
	}
	if _, dup := replyCodes[name]; dup {
		return fmt.Errorf("reply code %q is registered twice", name)
	}
	seen := map[int]bool{}
	for _, m := range replyPlaceholderRe.FindAllStringSubmatch(english, -1) {
		n, _ := strconv.Atoi(m[1])
		seen[n] = true
	}
	if strings.Count(english, "%") != strings.Count(english, "$s") || len(seen) != len(argNames) {
		return fmt.Errorf("reply code %q: the text %q does not use exactly %%1$s to %%%d$s", name, english, len(argNames))
	}
	for i := 1; i <= len(argNames); i++ {
		if !seen[i] {
			return fmt.Errorf("reply code %q: the text %q lacks %%%d$s", name, english, i)
		}
	}
	return nil
}

func registerReplyCode(name, english string, failed bool, argNames []string) *replyCode {
	if err := validateReplyCode(name, english, argNames); err != nil {
		panic(err.Error())
	}
	c := &replyCode{name: name, english: english, argNames: argNames, failed: failed}
	replyCodes[name] = c
	return c
}

func newReplyCode(name, english string, argNames ...string) *replyCode {
	return registerReplyCode(name, english, false, argNames)
}

func newFailedReplyCode(name, english string, argNames ...string) *replyCode {
	return registerReplyCode(name, english, true, argNames)
}

func (c *replyCode) key() string { return "daemon_reply_" + c.name }

func registeredReplyCodes() []*replyCode {
	out := make([]*replyCode, 0, len(replyCodes))
	for _, c := range replyCodes {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func (c *replyCode) checkedArgs(args []string) []string {
	if len(args) != len(c.argNames) {
		panic(fmt.Sprintf("reply code %q takes %d args, got %d", c.name, len(c.argNames), len(args)))
	}
	return append([]string{}, args...)
}

func (c *replyCode) reply(args ...string) commandReply {
	return commandReply{Code: c.name, Args: c.checkedArgs(args), Failed: c.failed}
}

func (c *replyCode) notice(args ...string) NotificationData {
	return NotificationData{Code: c.name, Args: c.checkedArgs(args)}
}

func (c *replyCode) render(args []string) string {
	return replyPlaceholderRe.ReplaceAllStringFunc(c.english, func(p string) string {
		n, _ := strconv.Atoi(replyPlaceholderRe.FindStringSubmatch(p)[1])
		return args[n-1]
	})
}

func renderReply(code string, args []string) (string, bool) {
	c, ok := replyCodes[code]
	if !ok || len(args) != len(c.argNames) {
		return "", false
	}
	return c.render(args), true
}
