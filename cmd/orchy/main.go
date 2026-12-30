// orchy installs orchyd, the daemon that runs your rooms, says how it is, and
// works the rooms from a terminal.
package main

import (
	"flag"
	"fmt"
	"os"
)

// source is the checkout this was built from, set when orchy installs itself,
// so that `orchy --install` updates from anywhere.
var source string

const help = `Usage:
  orchy --install [--now]
  orchy --status
  orchy --uninstall
  orchy pause [<room>]
  orchy resume [<room>]
  orchy queue <room>
  orchy queue <room> add <text>
  orchy queue <room> edit <number> <text>
  orchy queue <room> move <number> <to>
  orchy queue <room> urgent <number>
  orchy queue <room> after <number> <other room>|none
  orchy queue <room> cancel <number>
  orchy crew <room>
  orchy crew <room> set <file>
  orchy phone on|off
  orchy join <address>
  orchy backup <file>
  orchy restore <file>
  orchy -h | --help

Description:
  Keep orchyd, the daemon that runs your rooms' agents, running on this Mac:
  from when you log in, and again if it ever stops. Agents then work, and spend
  up to each room's daily cap, whether or not a page or terminal is open. To
  stop the spending without removing anything, pause the room.

Commands:
  pause          Pause a room, or every room. Agents finish the step they are on
                 and make no more calls until you resume.
  resume         Take a room up again, or every room that was paused with them
                 all.
  queue          Show a room's Queue, the work waiting behind its goal, and add
                 to it, change an item, give it another place, drop it, or mark
                 it urgent, which sets the goal aside for it. after has an item
                 wait until the goal another room is on has finished.
  crew           Print a room's settings and crew as JSON, to keep or edit, or
                 give a room the ones in such a file. Members the file doesn't
                 name stay.
  phone          Let your iPhone and other computers reach orchy over your own
                 Tailscale network, or no more. It asks before it makes this
                 Mac's name there public.
  join           On another Mac: work with the rooms on the Mac at that https
                 address. Its notifications, menu bar item and these commands
                 then work here too, and orchy here stays the same version. The
                 page there says how to get this on a Mac that has no orchy yet.
                 A Mac that joins keeps copies of the rooms, and offers the last
                 one to a new Mac that has none.
  backup         Write every room to a file, without the keys. Macs that joined
                 keep copies by themselves.
  restore        Put such a file's rooms on a Mac that has none yet.

Options:
  --install      Build orchy from its checkout, or get the newest release where
                 there is none, put orchyd, orchy and orchy-tui
                 in ~/.local/bin, the app that shows its notifications in
                 ~/Applications, and start orchyd as a login agent. Run it
                 again after a git pull to update; a release updates itself.
                 It won't interrupt agents that are working.
  --now          With --install, update even while agents are working. What they
                 were doing starts again afterwards.
  --status       Say whether orchyd is running, and how each room is.
  --uninstall    Stop orchyd and remove it and its login agent. Rooms are kept.
  -h, --help     Show this help.

Examples:
  go run ./cmd/orchy --install    the first time, from the checkout
  orchy --status
  git pull && orchy --install
  orchy pause
  orchy queue my-app add "Update the Go toolchain"
  orchy --uninstall
`

func main() {
	install := flag.Bool("install", false, "")
	now := flag.Bool("now", false, "")
	status := flag.Bool("status", false, "")
	uninstall := flag.Bool("uninstall", false, "")
	flag.Usage = func() { fmt.Fprint(flag.CommandLine.Output(), help) }
	flag.Parse()

	s, err := standard()
	if err == nil {
		switch {
		case flag.NArg() > 0 && flag.NFlag() == 0:
			err = s.work(flag.Args())
		case flag.NArg() > 0 || flag.NFlag() == 0 || (*now && !*install) || (*install && (*status || *uninstall)) || (*status && *uninstall):
			flag.Usage()
			os.Exit(2)
		case *install && s.of != nil:
			err = fmt.Errorf("orchy here follows %s and updates itself from it. Run orchy --install there", s.of.Host)
		case *install:
			err = s.install(*now)
		case *uninstall:
			err = s.uninstall()
		default:
			err = s.status()
		}
	}
	if err == errUsage {
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "orchy:", err)
		os.Exit(1)
	}
}
