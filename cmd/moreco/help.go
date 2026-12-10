package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

// command describes a moreco command: how it is listed by `moreco help`, the
// help `moreco help NAME` and `moreco NAME -h` print, and what it runs.
type command struct {
	name    string
	args    string // the arguments, as shown after the name in the usage line
	summary string // one sentence, for the command list
	details string // paragraphs after the summary in the command's help
	run     func(c *command, args []string, out io.Writer) error
}

// commands lists every command in the order `moreco help` shows them. It is
// filled in by init, because the commands' functions refer back to it.
var commands []*command

func init() {
	commands = []*command{
		{
			name:    "init",
			args:    "<remote>",
			summary: "Set up the store from a git remote you control.",
			details: `Clones the store, a git repository you own (an empty private one is fine),
to the user cache directory, or to $MORECO_STORE if set, and adds its
moreco.yaml if it's missing. Run it once on each machine.

Example:
  moreco init git@github.com:you/my-configs.git`,
			run: cmdInit,
		},
		{
			name:    "link",
			args:    "[--name NAME]",
			summary: "Register the current repository in the store.",
			details: `Records the repository's remotes and first commit in moreco.yaml, under a
store folder that holds its files. Clones and worktrees of the same project
find the folder by either one.

Without --name, a folder already holding this project is reused (and gains
this clone's remote); otherwise one is named after the remote.`,
			run: cmdLink,
		},
		{
			name:    "info",
			summary: "Show the store and how the current repository maps to it.",
			run:     cmdInfo,
		},
		{
			name:    "config",
			args:    "[--edit]",
			summary: "Show or edit which files this repository syncs.",
			details: `Shows the include and exclude patterns of the current repository's store
folder. With --edit, opens them in your editor (git's: core.editor,
$GIT_EDITOR, $VISUAL or $EDITOR) and saves them to the store when you close
it; an emptied file changes nothing.

The settings are shared by every clone and worktree of the project. See
"moreco config --edit" for how patterns work.`,
			run: cmdConfig,
		},
		{
			name:    "pull",
			summary: "Bring this worktree's files up to date from the store.",
			details: `Files you haven't edited since the last sync are replaced by the store's
versions; your edits are merged with the store's changes, like git does.
When both changed the same lines, the file gets conflict markers: fix it,
then run "moreco resolve" and "moreco push".`,
			run: cmdPull,
		},
		{
			name:    "push",
			args:    "[-m MESSAGE]",
			summary: "Save this worktree's files to the store.",
			details: `Like git, push refuses when the store has changes you haven't pulled, and
while files are in conflict. Files you deleted are deleted from the store.
Absolute paths into the repository are saved as {{moreco:root}}, so they
point at the right worktree when pulled.`,
			run: cmdPush,
		},
		{
			name:    "status",
			summary: "Compare this worktree, its last sync and the store.",
			details: `Lists each changed file with two columns, like "git status --short": the
first for this worktree, the second for the store, both relative to the
last sync. M is modified, A added and D deleted. UU marks a conflict, and
-- a file the project's own git tracks, which moreco leaves alone.`,
			run: cmdStatus,
		},
		{
			name:    "diff",
			args:    "[--store] [-U N] [--color WHEN] [--exit-code] [PATH...]",
			summary: "Show local edits since the last sync, or the store's changes.",
			details: `Without --store, shows what you changed since the last sync: what push
would save. With --store, shows what the store changed since then: what
pull would bring. PATHs limit the diff to those files or directories.`,
			run: cmdDiff,
		},
		{
			name:    "resolve",
			args:    "[FILE...]",
			summary: "Mark conflicted files as resolved.",
			details: `Run it after fixing the conflict markers pull left in a file. Without
FILEs, it resolves every file in conflict. Files still containing conflict
markers are refused.`,
			run: cmdResolve,
		},
		{
			name:    "hook",
			args:    "install | uninstall",
			summary: "Pull automatically into every new worktree of this repository.",
			details: `"hook install" adds a post-checkout hook that runs "moreco pull" when
"git worktree add" creates a worktree. Anything else in an existing hook
is kept, and the hook never fails the checkout. "hook uninstall" removes
it again.`,
			run: cmdHook,
		},
		{
			name:    "version",
			summary: "Print the moreco version.",
			run:     cmdVersion,
		},
		{
			name:    "help",
			args:    "[COMMAND]",
			summary: "Show this list, or a command's help.",
			run:     cmdHelp,
		},
	}
}

func lookup(name string) *command {
	for _, c := range commands {
		if c.name == name {
			return c
		}
	}
	return nil
}

// printUsage prints the overview: what moreco is and its commands.
func printUsage(w io.Writer) {
	fmt.Fprint(w, `moreco keeps per-repository editor config (.vscode/launch.json, tasks.json,
...) in a private git repository, the store, and restores it into any clone
or worktree.

Usage:
  moreco <command> [arguments]

Commands:
`)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, c := range commands {
		fmt.Fprintf(tw, "  %s\t%s\n", c.name, c.summary)
	}
	tw.Flush()
	fmt.Fprint(w, `
Run "moreco help <command>" or "moreco <command> -h" for a command's details.

Getting started:
  moreco init git@github.com:you/my-configs.git   # once per machine
  cd ~/src/my-project && moreco link              # once per project
  moreco push                                     # save .vscode files
  moreco hook install                             # new worktrees pull them

The store is cloned to $MORECO_STORE, or to the user cache directory.
`)
}

// usageLine is the command's one-line synopsis.
func (c *command) usageLine() string {
	if c.args == "" {
		return "moreco " + c.name
	}
	return "moreco " + c.name + " " + c.args
}

// printHelp prints the command's full help, including the flags defined on fs.
func (c *command) printHelp(w io.Writer, fs *flag.FlagSet) {
	fmt.Fprintf(w, "Usage:\n  %s\n\n%s\n", c.usageLine(), c.summary)
	if c.details != "" {
		fmt.Fprintf(w, "\n%s\n", c.details)
	}
	var flags []*flag.Flag
	fs.VisitAll(func(f *flag.Flag) { flags = append(flags, f) })
	if len(flags) == 0 {
		return
	}
	fmt.Fprint(w, "\nFlags:\n")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, f := range flags {
		arg, text := flag.UnquoteUsage(f)
		name := dashed(f.Name)
		if arg != "" {
			name += " " + strings.ToUpper(arg)
		}
		if f.DefValue != "" && f.DefValue != "false" {
			text += fmt.Sprintf(" (default %s)", f.DefValue)
		}
		fmt.Fprintf(tw, "  %s\t%s\n", name, text)
	}
	tw.Flush()
}

// errNoCommand is moreco run without arguments: main prints the overview.
var errNoCommand = errors.New("no command given")

// errHelpShown reports that a command printed its help instead of running.
var errHelpShown = errors.New("help shown")

// usageError is a command used wrongly. main prints it with the usage line
// and exits with status 2.
type usageError struct {
	cmd *command // nil for a problem before a command was chosen
	msg string
}

func (e *usageError) Error() string { return e.msg }

func (c *command) usageErr(format string, a ...any) error {
	return &usageError{cmd: c, msg: fmt.Sprintf(format, a...)}
}

// flags returns an empty flag set for the command; define its flags, then
// call c.parse.
func (c *command) flags() *flag.FlagSet {
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // errors and help are printed by us
	fs.Usage = func() {}
	return fs
}

// parse parses args into fs. On -h or --help it prints the command's help to
// out and returns errHelpShown; a bad flag becomes a usageError.
func (c *command) parse(fs *flag.FlagSet, args []string, out io.Writer) error {
	err := fs.Parse(args)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, flag.ErrHelp):
		c.printHelp(out, fs)
		return errHelpShown
	default:
		return c.usageErr("%s", flagError(err))
	}
}

// flagError rewords the flag package's errors, which name every flag with a
// single dash.
func flagError(err error) string {
	msg := err.Error()
	if name, ok := strings.CutPrefix(msg, "flag provided but not defined: -"); ok {
		return "unknown flag " + dashed(name)
	}
	if name, ok := strings.CutPrefix(msg, "flag needs an argument: -"); ok {
		return dashed(name) + " needs a value"
	}
	if rest, ok := strings.CutPrefix(msg, "invalid value "); ok {
		// invalid value "x" for flag -U: parse error
		if value, flagName, ok := strings.Cut(rest, " for flag -"); ok {
			flagName, _, _ = strings.Cut(flagName, ":")
			return fmt.Sprintf("invalid value %s for %s", value, dashed(flagName))
		}
	}
	return msg
}

// dashed spells a flag the way the help shows it: -m, --name.
func dashed(name string) string {
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}

// printUsageError prints a usage error to w, with what to run for help.
func printUsageError(w io.Writer, e *usageError) {
	if e.cmd == nil {
		fmt.Fprintf(w, "moreco: %s\nRun \"moreco help\" for the list of commands.\n", e.msg)
		return
	}
	fmt.Fprintf(w, "moreco %s: %s\nUsage: %s\nRun \"moreco help %s\" for details.\n",
		e.cmd.name, e.msg, e.cmd.usageLine(), e.cmd.name)
}

func cmdHelp(c *command, args []string, out io.Writer) error {
	fs := c.flags()
	if err := c.parse(fs, args, out); err != nil {
		return err
	}
	switch fs.NArg() {
	case 0:
		printUsage(out)
		return nil
	case 1:
		target := lookup(fs.Arg(0))
		if target == nil {
			return c.usageErr("unknown command %q", fs.Arg(0))
		}
		// Every command prints its own help, flags included, on -h.
		err := target.run(target, []string{"-h"}, out)
		if errors.Is(err, errHelpShown) {
			return nil
		}
		return err
	}
	return c.usageErr("expected at most one command")
}

func cmdVersion(c *command, args []string, out io.Writer) error {
	fs := c.flags()
	if err := c.parse(fs, args, out); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return c.usageErr("expected no arguments")
	}
	fmt.Fprintln(out, "moreco", versionString())
	return nil
}
