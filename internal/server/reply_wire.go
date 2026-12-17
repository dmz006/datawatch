package server

import "fmt"

type commandReply struct {
	Code   string   `json:"code"`
	Args   []string `json:"args"`
	Failed bool     `json:"failed"`
}

func ReplyFailureText(code string, args []string) (string, error) {
	text, ok := renderReply(code, args)
	if !ok {
		return "", fmt.Errorf("the daemon answered with the code %q, which this program does not know with %d values", code, len(args))
	}
	for i, name := range replyCodes[code].argNames {
		if name == "detail" {
			return args[i], nil
		}
	}
	return text, nil
}
