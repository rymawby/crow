package main

import (
	"fmt"
	"io"
	"os"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/cli"
	"crow/tui/internal/ui"
)

const version = "0.2.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "-h", "--help", "help":
			usage(stdout)
			return 0
		case "--version":
			fmt.Fprintln(stdout, "crow terminal "+version)
			return 0
		case "capture", "capture-url", "handle-url", "inbox", "card", "link", "linkage", "migrate-native",
			"automation", "settings", "orchestration", "t3", "host":
			return cli.Run(args, cli.Env{Stdout: stdout, Stderr: stderr, Stdin: os.Stdin})
		}
	}
	var paths []string
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			usage(stdout)
			return 0
		}
		if arg == "--version" {
			fmt.Fprintln(stdout, "crow terminal "+version)
			return 0
		}
		paths = append(paths, arg)
	}
	model, err := ui.New(ui.Options{Paths: paths})
	if err != nil {
		fmt.Fprintln(stderr, "crow:", err)
		return 1
	}
	program := tea.NewProgram(model)
	if _, err := program.Run(); err != nil {
		fmt.Fprintln(stderr, "crow:", err)
		return 1
	}
	return 0
}

func usage(output io.Writer) {
	fmt.Fprint(output, `Crow terminal — Markdown, Obsidian Kanban, Inbox and Linkage

Usage:
  crow [path ...]              open the terminal UI
  crow capture ...             capture to Inbox with the TUI closed
  crow capture-url <url>       handle one crow://add-card URL
  crow handle-url <url>        route crow:// and linkage:// at the OS edge
  crow inbox list|file|remove|resume|cancel
  crow card create|status|move|body|complete|roles
                               guarded card creation, lifecycle, moves and role resolution
  crow orchestration run|adapters
                               role run records, harness adapters and guarded local merge
  crow link import|list|open   import or open Linkage references
  crow migrate-native <copy>   explicitly import a native Crow workspace copy
  crow automation status|acknowledge|dispatch|poll|complete
  crow settings show|set       automation rules, T3 project locations and default agent provider
  crow t3 draft|start|status|complete|poll   manual T3 Code handoff
  crow host serve|status|snapshot|stop      persistent Neovim/agent session host

The terminal starts in Inbox unless an explicit marked Kanban board or a
resumable standalone board applies. A Markdown file path joins the workspace as
a note membership discoverable through Ctrl+P and note detail. A folder path is
authorized as a vault (notes are indexed for links, not added as cards). A
Markdown file with the Obsidian Kanban marker opens as a standalone board.

Environment:
  CROW_WORKSPACE_PATH          override the terminal workspace JSON
  CROW_CAPTURE_STAGING         shared staged-capture hand-off folder
  CROW_CAPTURE_ATTACHMENTS     durable captured-attachment store
  CROW_LINKAGE_PLIST           Linkage preferences plist for an explicit import
  CROW_LOCK_FIXTURE            development-only advisory lock JSON
  CROW_OBSIDIAN_APP            installed Obsidian app used only for availability checks
  CROW_INBOX_FOLDER            Crow application folder for owned Inbox notes (default: Inbox beside workspace)
  CROW_SESSION_ROOT            session host state/transcripts root (default: sessions beside workspace)
  CROW_KEYBINDINGS_PATH        session keybindings JSON (default: keybindings.json beside workspace)
  CROW_PROJECT_FOLDERS_PATH    project-name-to-folder JSON (default: project-folders.json beside workspace)
  CROW_ROLES_PATH              role model configuration JSON (default: roles.json beside workspace)
  VISUAL / EDITOR              editor used for explicit card editing (default vi)

Keys in the TUI:
  arrows / h j k l             navigate
  enter                        open the focused card; reconnect a card's live agent session
  e                            edit in an isolated draft with a guarded save
  shift+arrows or shift+h j k l  move a card left/down/up/right
  shift+backspace                delete the focused board card
  space                        leader popup
  space space                  edit the selected card note in Neovim full-screen
  space shift+A                open Neovim + agent CLI split (persistent)
  space n a                    create a linked card/note, then open an agent session
  m                            full contextual action list
  i                            Inbox (default home; active and filed)
  ctrl+l                       Linkage history
  n                            new card on a standalone board
  a                            Inbox: add a Markdown file membership
  space f o                    open an Obsidian Kanban board
  space o                      open boards: switch, close, go back
  space u r                    automation rules and scripts
  /                            filter the focused standalone board
  ctrl+p                       command palette: boards, notes, views, rules
  ?                            help
  q                            quit (ctrl+c always quits)

Crow never deletes a source note when a membership or board card is removed.
`)
}
