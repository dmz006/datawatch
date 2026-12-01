package llm

// ClaudeSuggestionsOff is the assignment datawatch puts in front of every
// claude it starts in a pane. Claude Code's free-text suggestion is drawn in
// the input box and, with NO_COLOR=1, cannot be told from typed text. It holds
// for that command only: a claude a person starts is unchanged.
const ClaudeSuggestionsOff = "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=false"
