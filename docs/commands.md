# Command reference

Most people only ever type one command: `cadrei`. It opens your orchestrator, and from then on you just tell it what you need, in plain words. It runs the commands below for you.

So you don't need anything on this page to use cadrei. It's here for when you want to do something by hand, write a script, or see what your orchestrator ran.

A command acts on the crew of the folder or project you're in, or else on your default crew. `cadrei help` shows the everyday commands, and `cadrei help advanced` shows the rest.

## Open your orchestrator

### `cadrei`

Opens your orchestrator. The first time, it checks your tools, shows its plan and sets everything up when you press Enter. After that, it takes you back to the same chat.

| Option | What it does |
|---|---|
| `--tmux` | open in tmux, this one time |
| `--no-tmux` | open right in this terminal, this one time |
| `--detach` | start your orchestrator in tmux without opening it |
| `--fresh` | start a fresh chat instead of picking up the last one |

```bash
cadrei --no-tmux
```

On the first run's plan, **Enter** sets it all up, **p** does the same but opens in this terminal, **r** restores a crew from GitHub, and **q** quits. **a** adds a repo that has its own Claude Code settings anyway, and **o** shows up when there's an archived setup to bring back.

### `cadrei tmux [on|off] [--here]`

Says where your orchestrator opens, or changes it: `on` for tmux, `off` for this terminal. The change is saved in your crew, so it travels with a backup. Add `--here` to change it for this machine only. It applies the next time you run `cadrei`.

```bash
cadrei tmux off
```

### `cadrei hook [on|off|skip]`

The every-chat hook makes every new Claude Code chat open as your orchestrator. On its own, `cadrei hook` says whether it's on. `on` adds it, `off` removes it, and `skip` records your no when your orchestrator offers it.

```bash
cadrei hook off
```

## Crews

Your crew is your own folder of teams, members and settings, in `~/.cadrei/<name>`. Most people need just one.

### `cadrei new <name>`

Makes another crew in `~/.cadrei/<name>`.

```bash
cadrei new work
```

### `cadrei use <name>`

Makes a crew your default, the one commands use when you're outside every crew and project.

```bash
cadrei use work
```

### `cadrei pull`

Brings in what your crew's other machines backed up, with a git pull that replays your own commits on top. Your orchestrator runs it after its greeting. Your orchestrator's notes are never merged into one: when both machines changed a note, the other machine's keeps its name and this one's is kept beside it as `<name>.from-<machine>.md`, and when one deleted a note the other changed, the changed one stays. A clash in any other file stops it, changes nothing, and names the files. It commits your orchestrator's memory first. When another machine keeps that memory on its own now, this machine's notes are set aside, out of the backup, and the next `cadrei` moves them into its memory here. An uncommitted change of yours that clashes with what came in is named, and git keeps it in its stash. It names the files outside the memory that came in changed, a clash or not (`Pulled main's backup, which changed playbook.md`), since a pull can change your playbook and members too. Your orchestrator runs it without asking you. Members can't run it.

```bash
cadrei pull
```

## Teams and members

### `cadrei up <team|team/role> [project|dir]`

Starts a team, or one member of it, on a project or a folder. Your orchestrator usually does this for you. A member picks up its last chat.

| Option | What it does |
|---|---|
| `--fresh` | start with a fresh chat |
| `--model <model>` | use this model, for this start only |
| `--effort <level>` | use this effort (`low`, `medium`, `high`, `xhigh` or `max`), for this start only |

```bash
cadrei up dev/reviewer my-app --model sonnet
```

### `cadrei stop [team[/role]] [project]`

Stops a team, or one member. With no team, it stops every member of this crew after asking you first. It never stops your orchestrator.

| Option | What it does |
|---|---|
| `--all` | every member of every crew |
| `--yes` | don't ask first |
| `--fresh` | their next start is a fresh chat |

```bash
cadrei stop dev my-app
```

### `cadrei attach [team] [project]`

Opens a running team's windows, so you can watch a member or answer a question it's asking you. With no team, it opens your orchestrator in tmux. Leave again with Ctrl-b then d.

```bash
cadrei attach dev my-app
```

### `cadrei answer [<code> yes|no|<n>]`

Answers a member that's waiting on you: a permission prompt (`yes` or `no`), or a question (the number of your pick). With no code, it shows who's waiting, with the line that answers each. Each request has a short code, so an answer never lands on a prompt that changed in the meantime.

Your orchestrator runs it for you, and Claude Code asks you first, in its own permission prompt: your Yes there is the answer. The one exception is a routine question while `cadrei trust` is on (see below): there your orchestrator's answer goes out with no ask, and cadrei writes it down. You can also type it yourself, in your own terminal or as `! cadrei answer 7f3 yes` in your orchestrator. It refuses in a member, and in a chat it recognizes as Claude Code other than the orchestrator cadrei opened.

```text
$ cadrei answer
Waiting on you:

  7f3  The engineer on my-app wants to run a command:
         gh pr merge 42
       Allow it once:  cadrei answer 7f3 yes
       Say no:         cadrei answer 7f3 no

  k2m  The writer in docs asks: Upload resume.pdf to the signing site?
         1. Yes
         2. No
       Answer:         cadrei answer k2m 1

$ cadrei answer 7f3 yes
✓ Allowed once: the engineer on my-app can run gh pr merge 42.
```

`yes` only ever picks the plain "Yes", the one-time allow, never a choice that allows more or changes the member's mode. `no` stops the member's turn: it waits for what to do instead. A few seconds after a prompt shows, cadrei also reads its other choices off the member's screen, like "Yes, and don't ask again" or a plan's "Yes, manually approve edits". The listing shows them word for word, and you pick one by its number: `cadrei answer 7f3 2`. A "don't ask again" choice is saved and lasts, and the listing and your orchestrator's ask say so. A choice that switches the member's permission mode (auto mode, accepting edits, bypassing permissions), one too long for cadrei to keep whole, or one that asks you to type what to do instead isn't offered. A question that takes several picks, or several questions at once, takes one answer per question, in order, with several picks for one joined by commas: `cadrei answer k2m 1,3 2`. Cadrei presses them one at a time, checks each step on the member's screen, and only sends them once the member's review shows exactly your answers. Some are answered in the member's window: a question with more than 6 options or more than 4 questions at once, a prompt cadrei can't check on the member's screen (anything but a command, a file to read, write or edit, a notebook, a page to fetch, a web search or an MCP tool, and a command over 8,000 characters), and a prompt that doesn't fit the member's window even after cadrei makes the window bigger for a moment to check it. `cadrei answer` says so, and your orchestrator's guard says so before it asks you.

A member that's just starting can wait on a start-up screen, like trusting its folder or logging in. Those get a code too. Pick an option by its number, and cadrei moves the screen's pointer there one key at a time, checking the screen before each key, then presses Enter. It won't say yes to trusting a folder `cadrei project trust` would refuse, and it never turns on bypass mode for you. A member stopped by Claude's safeguards gets a code as well. `cadrei answer <code> 1 <model>` stops it and starts it again on its chat with that model, for this start only, so your default model stays as it is. `cadrei answer <code> 2` stops it and starts it again in a new chat. If the safeguards stop it again, it gets a new code, and 2 is the way out.

### `cadrei compact <team>/<role> [project]`

Compacts an idle member's conversation: it types `/compact` into the member's window and presses Enter. A member that's working, or waiting on you, is left alone.

```bash
cadrei compact dev/engineer my-app
```

### `cadrei ls`

Shows your crew, your orchestrator, the running teams and what each member is doing (working, idle, waiting on you), and your projects.

| Option | What it does |
|---|---|
| `--all` | every crew, not just this one |

```bash
cadrei ls --all
```

## Projects

Your projects stay wherever they are. Cadrei just remembers where each one is on this machine. `cadrei project` on its own lists these commands.

### `cadrei project add <name> <repo> [team] [about]`

Clones a repo into your projects folder, adds it to your crew and trusts the folder in Claude Code. `<repo>` is `owner/repo` or a git URL. `team` is the team that usually handles it (`dev` if you leave it out), and `about` is one line for your orchestrator. Add `--no-trust` to skip the trust step. A repo with its own Claude Code settings isn't trusted until you run `cadrei project trust <name>`.

```bash
cadrei project add blog you/blog
```

### `cadrei project add <name> --path <dir>`

Adds a git folder you already have. Its repo comes from `origin`, or from `--repo <repo>`.

| Option | What it does |
|---|---|
| `--repo <repo>` | the project's repo, when `origin` isn't it |
| `--no-trust` | add it, but don't trust the folder in Claude Code |

```bash
cadrei project add app --path ~/code/app
```

### `cadrei project link <name> <dir> [--no-trust]`

Sets or changes where a project's folder is on this machine, and trusts the folder in Claude Code. Add `--no-trust` to skip that. A repo with its own Claude Code settings isn't trusted until you run `cadrei project trust <name>`.

```bash
cadrei project link blog ~/src/blog
```

### `cadrei project unlink <name> [--untrust]`

Removes a project from your crew. Its folder is never touched. `--untrust` also removes its trusted mark in Claude Code.

```bash
cadrei project unlink blog
```

### `cadrei project sync [--no-trust]`

Clones every project in your crew that isn't on this machine yet, and trusts each new folder in Claude Code. Add `--no-trust` to skip that. A repo with its own Claude Code settings isn't trusted until you run `cadrei project trust <name>`.

```bash
cadrei project sync
```

### `cadrei project trust <name> | --all`

Marks a project's folder (or every project's, with `--all`) as trusted in Claude Code, so members start there without the "do you trust this folder?" question. Only trust repos you trust: their own Claude Code settings and hooks run too.

```bash
cadrei project trust my-app
```

### `cadrei project path <name>`

Prints a project's folder.

```bash
cd "$(cadrei project path my-app)"
```

### `cadrei project dir [<folder>]`

Shows or sets the folder new clones go into. The first run sets `~/Developer` when nothing's set yet and your projects don't already share a folder in your home folder, or share one iCloud may sync. On a Mac, a folder in `~/Documents`, `~/Desktop` or iCloud Drive is set, with a warning: iCloud may sync those, which can mess with git.

```bash
cadrei project dir ~/Developer
```

## Permissions

Each member asks for its own permissions. These commands give every member the same grant, so they stop asking for it. The easy way is to tell your orchestrator, like "allow the members to run npm test".

### `cadrei allow [list]`

Lists the grants every member gets, numbered.

```bash
cadrei allow
```

### `cadrei allow add <rule>`

Grants a Claude Code permission rule to every member. Catch-all rules, like a bare `Bash`, are refused.

| Option | What it does |
|---|---|
| `--once` | for one task only, and removed afterwards |
| `--auto "<text>"` | instead of a rule, a plain-English sentence for Claude Code's auto mode, describing work that's expected |

```bash
cadrei allow add 'Bash(npm test)'
```

### `cadrei allow remove <rule|number|--once>`

Removes a grant, by its exact text or its number in the list. `--once` removes every one-time grant.

```bash
cadrei allow remove 2
```

A running member keeps the grants it started with. `cadrei allow` tells you which members to restart, and a restart picks up the same chat.

### `cadrei trust`

Says whether trust is on for this crew, since when, and how many answers were your orchestrator's. Trust is your say-so that your orchestrator may answer your members' routine questions for you, with no press from you. It's off until you turn it on. It only covers a question a member marked routine (the header `Routine`): one question with one pick, short enough for cadrei to show whole, with no preview and nothing that looks like a password or a key, from a member in `default`, `acceptEdits` or `auto` mode. It never covers a permission prompt, a plan approval, a start-up screen, a guard stop or a question without that mark. For a member in auto mode, each yes may help one action through that its auto mode would have stopped, and those are the serious ones. You'd see it in the log afterwards, and a log can't undo it. `cadrei trust on` says so before you type the word. It's not `cadrei project trust`, which is about a project's folder.

You can run it anywhere but in a member, also as `! cadrei trust` in your orchestrator, and your orchestrator may run it too. The guide has the whole story: [Letting your orchestrator answer routine questions](guide.md#letting-your-orchestrator-answer-routine-questions).

```bash
cadrei trust
```

### `cadrei trust on`

Turns trust on for this crew, on this machine. It works only in your own terminal, outside Claude Code: it shows what it covers and never covers, then waits for you to type the word `on`. Anything else leaves it off. Typing `! cadrei trust on` in your orchestrator is refused, and your orchestrator and your members can't run it. It stays on until you turn it off. It's kept in `~/.cadrei/config/trust.json`, never in your crew's git, and `cadrei uninstall` and `cadrei restore` leave it off. Run it again when cadrei says its counts can't be read: until then, nothing is answered for you.

```bash
cadrei trust on
```

### `cadrei trust off`

Turns trust off, so every question comes to you again. It works anywhere but in a member: in a terminal, as `! cadrei trust off` in your orchestrator, or by asking your orchestrator.

```bash
cadrei trust off
```

### `cadrei trust log [--all]`

Shows the answers to routine questions while trust was on, newest first: when, which member, the request's code, who answered (`your orchestrator` or `you`), the question and every option with `>` on the pick, and how it ended. It shows the 20 newest. It also says how many older lines were dropped when the log got too big, and warns when lines are missing that cadrei didn't drop itself, or when a line was changed so it can't be read anymore.

| Option | What it does |
|---|---|
| `--all` | every answer cadrei still has, the older file included |

```bash
cadrei trust log --all
```

## Backups and restore

There's no backup command: say "back up my crew to GitHub", and your orchestrator makes a private repo and pushes to it after every change.

To restore that backup on a new machine, run `cadrei` and press **r** on the first run's plan.

### `cadrei restore [<archive>]`

Brings back a setup you packed away with `cadrei uninstall --archive`. With several archives, it lets you pick one. You can also give it an archive folder.

```bash
cadrei restore
```

## Uninstall and archive

### `cadrei uninstall`

Shows its plan, asks, then stops your team and removes cadrei's links and hooks. Your crews and projects stay, and a reinstall plugs them back in. If you installed with Homebrew, it removes the program too, as the plan's last step.

| Option | What it does |
|---|---|
| `--dry-run` | show the plan, change nothing |
| `--yes` | don't ask first |
| `--keep-program` | keep the cadrei program |

```bash
cadrei uninstall --dry-run
```

### `cadrei uninstall --archive`

Does the same, and also packs every crew and this machine's settings into `~/.cadrei-archive`. Nothing is deleted. Add `--keep-program` to try cadrei fresh right away: the next `cadrei` is a brand-new user's first run. Also takes `--dry-run` and `--yes`.

```bash
cadrei uninstall --archive --keep-program
```

### `cadrei uninstall --all`

Deletes every crew, every archive and all of cadrei's settings, leaving nothing of cadrei. Your projects' folders always stay. It can't be undone, so you type `delete everything` to confirm. Takes `--dry-run` and `--keep-program`, and `--confirm "delete everything"` when there's no terminal to type in.

```bash
cadrei uninstall --all --dry-run
```

## For tool builders

### `cadrei ls --json`

Prints the same data as `cadrei ls`, as JSON, for your own scripts and apps. [For tool builders](tools.md) describes every field.

| Option | What it does |
|---|---|
| `--watch` | keep running, and print a new line each time something changes |
| `--all` | every crew |
| `--json-version 1` | pin the JSON version you read |

```bash
cadrei ls --json --watch
```

## Health and help

### `cadrei --check`

Runs the full health check, and offers to fix what it can. It ends with `✓ Everything looks good.` when it is.

```bash
cadrei --check
```

### `cadrei --version`

Shows the version, and how cadrei was installed. `-v` works too.

```bash
cadrei --version
```

### `cadrei help [advanced]`

Shows the everyday commands. `cadrei help advanced` shows every command. `-h` and `--help` work too.

```bash
cadrei help advanced
```
