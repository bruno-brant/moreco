package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

// usageError is a command used wrongly: run prints it with a pointer to the
// command's help and exits with status 2.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usageErr(format string, a ...any) error {
	return &usageError{msg: fmt.Sprintf(format, a...)}
}

// run runs moreco with args and returns the exit status: 0, 1 when the
// command failed, 2 when it was used wrongly.
func run(args []string, out, errOut io.Writer) int {
	root := newRootCmd(out, errOut)
	root.SetArgs(args)
	cmd, err := root.ExecuteC()
	if err == nil {
		return 0
	}
	if err == errDiffFound {
		return 1
	}
	var usage *usageError
	if errors.As(err, &usage) || cmd == root {
		// cmd is the root for an unknown command or a misplaced flag.
		fmt.Fprintf(errOut, "%s: %v\nRun \"%s --help\" for usage.\n", cmd.CommandPath(), err, cmd.CommandPath())
		return 2
	}
	fmt.Fprintln(errOut, "moreco:", err)
	return 1
}

// noArgs refuses positional arguments.
func noArgs(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usageErr("unexpected argument %q", args[0])
	}
	return nil
}

// newRootCmd builds the moreco command tree, writing to out and errOut.
func newRootCmd(out, errOut io.Writer) *cobra.Command {
	cobra.EnableCommandSorting = false // list commands in the order of a workflow
	root := &cobra.Command{
		Use:   "moreco",
		Short: "Sync per-repository editor config through a private git repository",
		Long: `moreco keeps per-repository editor config (.vscode/launch.json, tasks.json,
...) in a private git repository, the store, and restores it into any clone
or worktree.

Getting started, in your project:
  moreco link git@github.com:you/my-configs.git   # once per project and machine
  moreco push                                     # save .vscode files
  moreco hook install                             # new worktrees pull them

Stores are cloned to the user cache directory, or to $MORECO_STORE.`,
		Version:       versionString(),
		SilenceErrors: true, // run prints them
		SilenceUsage:  true,
	}
	root.SetOut(out)
	root.SetErr(errOut)
	root.SetVersionTemplate("moreco {{.Version}}\n")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &usageError{msg: err.Error()}
	})

	root.AddCommand(
		&cobra.Command{
			Use:    "init <remote>",
			Short:  "Set up a store from a git remote you control",
			Hidden: true, // `moreco link <remote>` sets up the store too
			Long: `Clones a store, a git repository you own (an empty private one is fine), to
the user cache directory, or to $MORECO_STORE if set, and adds its
moreco.yaml if it's missing. "moreco link <remote>" does this too.`,
			Example: "  moreco init git@github.com:you/my-configs.git",
			Args: func(_ *cobra.Command, args []string) error {
				switch len(args) {
				case 0:
					return usageErr("missing the store's git remote")
				case 1:
					return nil
				}
				return usageErr("expected one argument, the store's git remote")
			},
			ValidArgsFunction: cobra.NoFileCompletions,
			RunE: func(cmd *cobra.Command, args []string) error {
				fmt.Fprintln(cmd.ErrOrStderr(), "moreco: `moreco init` is deprecated: `moreco link <remote>` in a project sets up the store too")
				return runInit(cmd.OutOrStdout(), args[0])
			},
		},
		linkCmd(),
		&cobra.Command{
			Use:   "info",
			Short: "Show the store and how the current repository maps to it",
			Args:  noArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return runInfo(cmd.OutOrStdout())
			},
		},
		configCmd(),
		pullCmd(),
		pushCmd(),
		statusCmd(),
		diffCmd(),
		&cobra.Command{
			Use:   "resolve [FILE...]",
			Short: "Mark conflicted files as resolved",
			Long: `Run it after fixing the conflict markers pull left in a file. Without
FILEs, it resolves every file in conflict. Files still containing conflict
markers are refused.`,
			RunE: func(cmd *cobra.Command, args []string) error {
				return runResolve(cmd.OutOrStdout(), args)
			},
		},
		hookCmd(),
		&cobra.Command{
			Use:   "version",
			Short: "Print the moreco version",
			Args:  noArgs,
			Run: func(cmd *cobra.Command, _ []string) {
				fmt.Fprintln(cmd.OutOrStdout(), "moreco", versionString())
			},
		},
	)
	return root
}

func statusCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Compare this worktree, its last sync and the store",
		Long: `Lists each changed file in a table. The WORKTREE and STORE columns say how
the file changed on each side since the last sync: new, modified, deleted,
or - for unchanged. conflict marks a file pull left conflict markers in.

Files that match the include patterns but that moreco leaves alone, because
the project's own git tracks them or they are symlinks, are only counted;
--all lists them too, marked ignored.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runStatus(cmd.OutOrStdout(), all)
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "also list the files moreco ignores")
	return cmd
}

func linkCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "link [<store-remote>]",
		Short: "Register the current repository in a store",
		Long: `Records the repository's remotes and first commit in the store's
moreco.yaml, under a store folder that holds its files. Clones and worktrees
of the same project find the folder by either one.

The store is a git repository you own (an empty private one is fine), given
by its remote. It's cloned to the user cache directory the first time, so
linking is all a new machine needs. Projects can use different stores, say
work and personal ones.

Without --name, a folder already holding this project is reused (and gains
this clone's remote); otherwise one is named after the remote.

The store is recorded in the repository's git config (moreco.store), so
every later command, in any of its worktrees, uses it. Without a remote,
link uses the store the project is already in, or the only one on this
machine; with several, it asks which one a new project goes to.`,
		Example: "  moreco link git@github.com:you/my-configs.git\n  moreco link",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 1 {
				return usageErr("expected at most one argument, the store's git remote")
			}
			return nil
		},
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			remote := ""
			if len(args) == 1 {
				remote = args[0]
			}
			return runLink(cmd.OutOrStdout(), name, remote)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "the `name` of the store folder for this repository")
	return cmd
}

func configCmd() *cobra.Command {
	var edit bool
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Show or edit which files this repository syncs",
		Long: `Shows the include and exclude patterns of the current repository's store
folder. With --edit, opens them in your editor (git's: core.editor,
$GIT_EDITOR, $VISUAL or $EDITOR) and saves them to the store when you close
it; an emptied file changes nothing. The file explains how patterns work.

The settings are shared by every clone and worktree of the project.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runConfig(cmd.OutOrStdout(), edit)
		},
	}
	cmd.Flags().BoolVar(&edit, "edit", false, "edit the settings, and save them to the store")
	return cmd
}

func pullCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Bring this worktree's files up to date from the store",
		Long: `Files you haven't edited since the last sync are replaced by the store's
versions; your edits are merged with the store's changes, like git does.
When both changed the same lines, the file gets conflict markers: fix it,
then run "moreco resolve" and "moreco push".` + ignoredHelp,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPull(cmd.OutOrStdout(), all)
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "also list the files moreco ignores")
	return cmd
}

func pushCmd() *cobra.Command {
	var msg string
	var all bool
	cmd := &cobra.Command{
		Use:   "push",
		Short: "Save this worktree's files to the store",
		Long: `Like git, push refuses when the store has changes you haven't pulled, and
while files are in conflict. Files you deleted are deleted from the store.
Absolute paths into the repository are saved as {{moreco:root}}, so they
point at the right worktree when pulled.` + ignoredHelp,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPush(cmd.OutOrStdout(), msg, all)
		},
	}
	cmd.Flags().StringVarP(&msg, "message", "m", "", "the store commit's `message` (default: one naming the files)")
	cmd.Flags().BoolVarP(&all, "all", "a", false, "also list the files moreco ignores")
	return cmd
}

// ignoredHelp ends the help of the commands that only count ignored files.
const ignoredHelp = `

Files that match the include patterns but that moreco leaves alone, because
the project's own git tracks them or they are symlinks, are only counted;
--all lists them too.`

func diffCmd() *cobra.Command {
	var o diffOptions
	cmd := &cobra.Command{
		Use:   "diff [PATH...]",
		Short: "Show local edits since the last sync, or the store's changes",
		Long: `Without --store, shows what you changed since the last sync: what push
would save. With --store, shows what the store changed since then: what
pull would bring. PATHs limit the diff to those files or directories.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDiff(cmd.OutOrStdout(), o, args)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&o.store, "store", false, "show the store's changes since the last sync (what pull would bring)")
	f.IntVarP(&o.context, "unified", "U", 3, "show `n` lines of context")
	f.StringVar(&o.color, "color", "auto", "`when` to colorize the output: auto, always or never")
	f.BoolVar(&o.exitCode, "exit-code", false, "exit with status 1 if there are differences")
	cmd.RegisterFlagCompletionFunc("color", cobra.FixedCompletions(
		[]string{"auto", "always", "never"}, cobra.ShellCompDirectiveNoFileComp))
	return cmd
}

func hookCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hook",
		Short: "Pull automatically into every new worktree of this repository",
		Long: `"hook install" adds a post-checkout hook that runs "moreco pull" when
"git worktree add" creates a worktree. Anything else in an existing hook
is kept, and the hook never fails the checkout. "hook uninstall" removes
it again.`,
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "install",
			Short: "Install the hook in this repository",
			Args:  noArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return runHook(cmd.OutOrStdout(), false)
			},
		},
		&cobra.Command{
			Use:   "uninstall",
			Short: "Remove the hook from this repository",
			Args:  noArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return runHook(cmd.OutOrStdout(), true)
			},
		},
		// git runs "moreco hook post-checkout <old> <new> <flag>". It's not
		// for people, its arguments aren't flags, and it never fails.
		&cobra.Command{
			Use:                "post-checkout",
			Hidden:             true,
			DisableFlagParsing: true,
			Run: func(_ *cobra.Command, args []string) {
				hookPostCheckout(args)
			},
		},
	)
	return cmd
}
