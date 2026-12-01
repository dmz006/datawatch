---
docs:
  index: true
  topics: [acceptance, done-when, autonomous, operator]
exec_steps:
  - tool: acceptance_view
    description: Show every "done when" list in short, with open items grouped by reason (needs acceptance.mode report)
    args: {}
    read_only: true
  - tool: acceptance_report
    description: Run the standing check; it only reports
    args: {}
    read_only: true
---

# "Done when" lists

A request can carry a short list of **done when** statements. The list is fixed
before work starts, and each item reads **met**, **not met**, **cannot tell** or
**unchecked**. Only a list whose every item is met reads done.

**This is report only.** With the setting on, datawatch keeps and checks lists.
It does not hold, block or merge anything because of them.

**What this version does not do yet:**

- datawatch creates, fixes and checks a list by itself only for its
  [requests](requests.md). You create every other list through the surfaces
  below, and datawatch never checks those.
- **No command is run on any list**, and no live source is wired.
  For a request's list, datawatch supplies the version of the work and the
  delivery receipt, so its file and receipt items can be checked. A request
  takes no command item, and a review item reads cannot tell.
- On a list you make here, command, state, receipt and review items stay
  **unchecked**. Confirm items and acceptance without proof work.
- Only a run closes a list that holds something a run has to read (a command,
  state, receipt or review item, or a confirm item about the work), unless that
  item is accepted without proof. Since nothing runs a list you make, such a
  list never reads done today, even with every answer given. It can read done
  only when each item is a plain confirm item or is accepted without proof.
- It does not stop a worker from changing its own list. It records every change
  and shows it against the first fixed version. Rules about who may change a
  list come with the authentication work.

## Turn it on

```bash
datawatch config set acceptance.mode report
```

The other values are `off` (default) and nothing else. The MCP tools appear in
the tool list after a daemon restart; the other surfaces work at once.

## Make a list

```bash
datawatch acceptance edit caterer --source research \
  --ask "Compare three caterers for 40 people. Say how each handles allergies."
datawatch acceptance show caterer
```

The ask is kept word for word. Every sentence of it that no item covers becomes
an open item, including headings and lines ending in `:`. Signs such as `>`,
`<`, `%` and a minus before a number are part of a sentence. A sentence that
asks for two things ("do A and B") is still one item. To cover a sentence yourself, give an item whose `from` quotes the
whole sentence:

```json
[{"id": "compared", "statement": "Three caterers are compared, each price with a source",
  "from": "Compare three caterers for 40 people", "method": "confirm"}]
```

```bash
datawatch acceptance edit caterer --items items.json
datawatch acceptance freeze caterer --hash <hash shown by show>
```

`freeze` fixes exactly the list you read. If it changed since, it is refused.

## Answer

```bash
datawatch acceptance confirm caterer compared --answer yes --words "I checked all three quotes"
datawatch acceptance confirm caterer list --answer yes --hash <hash> --words "Nothing in my ask is missing"
datawatch acceptance accept caterer d-answers --reason "no reviewer yet" --words "accept it"
```

- Confirming `list` says the list covers the whole ask. Without that (or a
  reviewer) a list reads "met, but nobody has checked that the list covers the
  ask".
- An accepted item reads **accepted without proof**, never met.
- An answer datawatch can see may be the doer's is shown as a claim and does not
  count. A model tool with no known session, a session while the doers are
  unknown, and a federation peer are all claims.
- **Limit: who counts is recorded, not enforced.** datawatch does not verify who
  is behind a call made with the daemon's own token, including what such a call
  says about itself, and it counts chat messages as a person's. Do not treat a
  counted answer as proof of who gave it. Caller identity comes with the
  authentication work.
- A counted answer or acceptance reopens a closed list: a run has to read the
  versions again before it reads done.

## How a list reads

| Reads | Meaning |
|---|---|
| done | every item was met on the versions the closing run read |
| answered, but the current versions have not been checked since | nothing is missing, and no run has closed the list since the last answer. It is not done |
| done, accepted without proof | as above, with one or more items you accepted |
| not met / open / waiting | something failed, is unproven, or is not due yet |
| failure now reported, still broken | an item only reports the failure |
| the list is too thin for the ask | only default or receipt items |
| met, but nobody has checked that the list covers the ask | coverage is unconfirmed |
| met on a changed list | the list changed after it was fixed and the changes still wait for a review, or drop or weaken part of the request and wait for the operator. It is not done |
| finished, not accepted | something reported the work finished and the list does not read done. A report of "done", from the worker or anything else, never makes a list done |
| the ask changed | later words were added and the list has not been revised |
| delivered / filed | receipt only, on a delivery list datawatch made. Neither means done. A list you make never reads this way |
| no criteria | there is no list, or it has no items |

## Checks that run a command

**In this version no command is run, on any list.** The rest of this section
says how a command item is judged once datawatch runs commands.

A command item names a **project check**: a saved command you register in the
config file. No API, tool, chat command or web page can write one.

```yaml
acceptance:
  mode: report
  project_checks:
    export-test:
      command: go test -count=1 -v -run TestExport ./export/
      inputs: [Makefile, export/testdata]
      expect:
        - pass: "--- PASS: TestExport"
          fail: "--- FAIL: TestExport"
```

- datawatch runs it on a clean copy of the exact version. Untracked and
  uncommitted files are not there, and the copy has no `.git` folder.
- Exit 0 alone proves nothing: every `pass` line must appear. A line counts only
  when it **starts** with the text (spaces before it are ignored) and says
  nothing after it about being skipped or to do (`SKIP`, `skipped`, `TODO`,
  `xfail`, `deselected`, `ignored`, `not run`) or that no tests ran (`no tests to
  run`, `no tests ran`, `no test files`, `collected 0 items`, `running 0
  tests`). Only the matched line is read: a short text such as `PASS` can sit on
  a line of its own while another line says no tests ran, so name the test. A
  timestamp or other prefix makes the item read cannot tell. The `fail` line of the start run is read the
  same way.
- An item that has to show work was done (`change: true`,
  `before: fail_first`) needs a start run that finished and showed the `fail`
  line.
- **An unknown start closes nothing.** A command or state item reads cannot tell
  when how it stood before the work is not known, also without `change: true`:
  the start run timed out, was killed, was cut or missed a tool; no start
  version could be read; or a source gave no fresh answer at the start. A
  command or script the work itself adds can be such a missing tool. Saving the
  item again runs its start run again if a start version was recorded (and shows
  as a change); otherwise accept it without proof. On a scheduled run's own list,
  one reading tied to that run needs no start value; a file item or an
  observation window still does, and reads cannot tell there.
- Once any check turns out to have passed before the work, the list reads done
  only if some other command or state item that had to see a change shows one. A
  person's yes does not. The one other way is to accept the missing proof itself
  without proof: each already true check (it then reads accepted without proof),
  or a command or state item that had to see a change. The list then reads
  "done, accepted without proof". Accepting any other item changes nothing.
- `inputs` are frozen. If one differs, the item reads cannot tell until you save
  the item again after reviewing it. That shows as a change.

## Sources and default items

datawatch sets a list's rules from what it knows. A source **you** name only adds
that source's default items: your list is held to every rule, the same as a list
of unknown source (kind `other`, or `change` for the change sources).

| Source you name | Default items added |
|---|---|
| `report`, `research`, `design`, `docs` | delivered to the requester, each question answered, what was not checked |
| `automaton`, `bug`, `code`, `operation`, `rule` | the running system shows the asked state, the change is connected and used |
| `message`, `intake`, `handoff`, `question` | the recipient received it |
| anything else | none |

A `schedule` source also adds two run items. The lighter **delivery** and
**deliverable** kinds are only for datawatch's own request sources, which do not
exist yet. On those lists, removing or changing one of datawatch's default items
shows as a change, also before the list is fixed. No request can claim to be one
of those sources. `datawatch acceptance catalog` shows the default items.
`acceptance.defaults_file` (config file only) replaces a kind's list or adds a
pack; the `software` pack is opt-in.

## The independent reviewer

The reviewer is connected. With `acceptance.reviewer_model` set, each run is a
fresh one-shot Claude Code session (named `acceptance-review-<id>`, in a folder
of its own under the data folder, never in a project) that writes its reply to a
file datawatch reads. It needs the `claude-code` model entry to allow `check`
work. With the setting empty every item that needs a reviewer reads cannot tell
("no reviewer") and stays not done. It has been proved with real Claude Code and
a scripted stand-in model, not yet with a real model.

- **Model:** `acceptance.reviewer_model`, a Claude Sonnet or Haiku name. Never
  Opus or any other model. Empty (the default) means no reviewer. The model
  that answered is read from the run's own Claude transcript; a run whose
  transcript names another model, none or more than one is not used.
- **Holds:** no run starts while a usage back-off (the burn guard sets one too)
  or a spent budget holds Claude; the items wait ("the review is held for
  usage") and nothing is asked of the model.
- **Who:** a run datawatch starts. A session that holds or held the work, wrote
  or changed the list, or a session started by one of those, cannot review it.
- **One run for a request:** it judges all judged items together and has to
  answer every one of them. A reply that misses one, names an unknown one or
  cannot be read gives no result.
- **What it is shown:** datawatch builds it: the files the work changed, the
  difference from the version at the start and the output of datawatch's own
  checks. If that cannot be handed over whole (over 200,000 bytes, over 200
  files, a file that is not text, no recorded start, or no change at all) no run
  starts and the items read cannot tell. It cannot open anything else.
- **Quotes:** a "met" counts only when datawatch itself finds every quoted line
  at the cited place: a file at the judged version, or a text datawatch saved.
  One wrong quote voids that item's "met". A true quote that is beside the
  point, and instructions planted in the work, are **not** caught by this.
- **One verdict** for each item text, version and reviewer setting. It is asked
  again only after a run that failed, within `acceptance.infra_retries`. A
  usage hold reads waiting.
- **What has no item:** when nothing else is open, the reviewer answers each
  sentence of the ask and says what no item asks for. Only a complete answer
  marks the list reviewed, and one that found a gap is not undone by asking
  again.
- **Drafting:** before a list is fixed it may propose items. It can only add:
  review, confirm or a registered project check, each quoting the ask word for
  word. It cannot replace or remove an item or supply a command. Its wording is
  a suggestion: the sentence of the ask it quotes is shown beside it (`ask_says`
  on REST and MCP, "The ask says" in the web table and in chat, except on an
  encrypted install, where chat carries no words).

## A list changed after it was fixed

**Adding items needs no review of the changes.** The added items still have to
be met, they stay shown beside the reading, and the changed list needs its
coverage confirmed or checked again. The changes are still reviewed when
anything else happened:

- an item of the first list was changed or removed;
- an item added later was afterwards changed or removed (if that leaves the
  list exactly as first fixed, there is no change left to review);
- words were added to the ask, or the reviewer setting changed;
- a new item offers an alternative: its statement says "or", "otherwise",
  "else" or "failing that" (other wordings of an alternative are not seen);
- a counted "no" on the changes was given and no counted "yes" has taken it
  back, or a reviewer found that a change asks for less.

Any change to a check's method, place, quoted words or proof needs a review,
even one that asks for more. A list changed in those ways reads done again only
after someone other than the worker reviews it.

- **Removed or weakened** items (checked another way or in another place, fewer
  words of the ask covered, less to prove) are the **operator's**. No session
  or model clears them. So is rewording an item made from your own sentence, or
  leaving words of the ask with no item.
- A counted **no**, on coverage or on the changes, stands for that exact list.
  A reviewer or a claim cannot overrule it, and a session cannot overrule the
  operator's.
- **Other changes** (rewording, or a change that asks for more) are cleared by
  the reviewer finding that the list still asks for everything, or by the
  `changes` answer below. A reviewer that finds a reduction sends it to the
  operator.

```bash
datawatch acceptance confirm caterer changes --answer yes --hash <hash> --words "I reviewed the changes"
```

The answer is tied to the list as read: another change needs another review.
datawatch takes an answer from neither a session nor a model tool as the
operator's. That is recorded, not verified.

## Where a list's gaps go

Part of the ask with no item, an item with no usable check and a list nobody has
reviewed are for the project's supervisor, never the session doing the work.
datawatch can decide where they go: to the session holding the supervisor role;
with none, to a newly started supervisor unless it is not set up, anything is
paused or a spending hold is on; otherwise they wait, and after the pickup
deadline they are the operator's. **Nothing delivers or starts anything yet.**
A supervisor reviewing a list approves no action.

## Receipt

A receipt item is met only when all of these hold:

- **Who:** the item's named recipient (`state.target`) took it. On a delivery-only
  list the current holder also counts. On any other list the holder is the one
  doing the work, so only a named recipient who has not done the work counts. An
  item with no named recipient and no holder is never met.
- **When:** the source states the time. It is not in the future, and not before
  the ask, its latest added words or the last time the work was replaced.
- **Which run:** for a scheduled run, the receipt carries that run's id and was
  made after the run was due. A schedule's own list is not a run.

A channel taking a message is not receipt. The only receipt source is the
delivery record of a [request](requests.md); on a list you make, a receipt item
stays unchecked.

## The standing check

```bash
datawatch acceptance report
```

It lists requests that started without a fixed list (I18), done without current
proof or on a changed list (I19) and changes without a record or without words
(I20). I18 needs the request sources to report their starts; until they do,
"starts seen" is 0 and I18 has checked nothing.

## Every surface

| Surface | Use |
|---|---|
| Web | the **Done when** table on an Automaton's overview; **All lists**; Settings → Done when |
| Command line | `datawatch acceptance list`, `show`, `edit`, `freeze`, `confirm`, `accept`, `report`, `catalog` |
| REST | `GET /api/acceptance`, `POST /api/acceptance/edit`, `/confirm`, `/accept`, `GET /api/acceptance/report`, `/catalog` |
| MCP | `acceptance_view`, `acceptance_edit`, `acceptance_confirm`, `acceptance_accept`, `acceptance_report`, `acceptance_catalog` |
| Chat | `acceptance`, `acceptance show <id>`, `acceptance confirm <id> <item> yes <words>`, `acceptance confirm <id> list\|changes yes <hash> <words>` (ids and results only on an encrypted install). The word is a command only while the setting is `report`; otherwise such a message is an ordinary message |
