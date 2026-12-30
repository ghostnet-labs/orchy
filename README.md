# orchy

Crews of AI agents that work on your projects on your own Mac, in rooms you can join, steer and leave running.

![A room in orchy: on the left a pull request waiting for approval, and each agent with its run live inside; the conversation in the middle; and the files changed on the right](design/room.png)

You say what you want. Morgan, the Director, splits it into tasks. Kai, the Engineer, does them in a virtual machine that reaches nothing but orchy. Rowan, the Reviewer, checks the result. You see every step and what it costs, and nothing leaves your Mac, such as a pull request, until you approve it.

One Mac runs the rooms. Your other Macs and your phone can open them from anywhere, over your own Tailscale network.

For a visual tour, with one goal you can step through, open [design/how-orchy-works.html](design/how-orchy-works.html) in a browser after cloning.

## What you need

- A Mac with Apple silicon. Rooms that work on code need macOS 26 or later; the rest works from macOS 14.
- An [Anthropic API key](https://platform.claude.com/settings/keys). Agents are paid for by use, on your account: a small bug fix has cost between $0.60 and $2. Every room, goal and agent has a spending limit that stops it, $20 a day for a new room. Claude agents can run on your own Claude plan instead, through the Claude Code you are signed in to.
- About 5 GB of disk for the Linux virtual machine. Projects that only build on a Mac need a macOS one, a 35 GB download.

Optional: a GitHub account, for pull requests; [Tailscale](https://tailscale.com), for your phone and other Macs; an OpenAI key, for a Reviewer from another company than the Engineer.

## Install it

Run this in Terminal ([what it does](bootstrap.sh)):

```sh
curl -fsSL https://raw.githubusercontent.com/ghostnet-labs/orchy/main/bootstrap.sh | bash
```

It opens orchy, where the setup goes through the rest one step at a time: your key, the virtual machines, GitHub, your other devices. It asks for your Mac password once, to install what keeps the virtual machines off your network. Stop whenever you like; it goes on from there. The app is called Orchy, in the Applications folder of your home folder. The same page opens in any browser, at http://127.0.0.1:7477.

## Give a crew its first job

1. Make a room: pick one of the git repositories on your Mac, or give a folder or an address on GitHub.
2. At the bottom of the room, say what you want, in plain words: "`export --csv` drops the last row. Fix it and add a test." Start with something small that your tests cover.
3. Watch, or leave. Morgan plans it and says what it should take. Write whenever you like: Morgan works out whether it's a question, new work or a change to what's under way.
4. When something needs you, a card comes up in the room, and as a notification. Read what it shows before you approve it: agents make mistakes.

The crew never touches your own checkout. Its work is on a branch of its own until you approve a pull request for it.

## Everyday commands

```sh
orchy --status                        # how every room is
orchy pause                           # stop every crew, and the spending; orchy resume goes on
orchy queue my-app add "Update Go"    # work for later
orchy-tui                             # the rooms in your terminal
orchy --help
```

orchy itself keeps running in the background, from when you log in. It costs nothing while its crews are idle or paused.

orchy updates itself: it looks for a new release every 15 minutes, and puts it in place once no agent is working. If the new one doesn't hold, it goes back to the one before and tells you. orchy settings, under This Mac, shows which one you have.

If your terminal can't find `orchy`, add this to `~/.zprofile` and open a new window: `export PATH="$HOME/.local/bin:$PATH"`.

## More Macs

- **Another Mac, for the same rooms.** On the first one, open a room's Settings, find "Your phone and other computers" and let your devices in. On the other Mac, sign in to Tailscale and install orchy with the command above. It finds the first Mac, if that is awake, and offers its rooms. The other Mac then gets the same app, notifications and commands, updates itself, and keeps copies of your rooms. Approving there takes Touch ID: the app asks once for a code that the first Mac shows. A browser on it works too, with a passkey. The first Mac's Settings also has one command that does all this without the page.
- **A new Mac in place of the first.** Install orchy on it and choose "Bring my rooms here". It takes them over from the old Mac. If that one is gone, another of your Macs puts its copy there.
- **Only one Mac?** Nothing copies your rooms by itself then. `orchy backup <file>` does.

## If something is wrong

- **An agent doesn't answer.** The room says why when it stopped at a limit. Otherwise see `orchy --status`, and the log in `~/Library/Logs/orchy/orchyd.log`.
- **Something in the setup didn't finish.** A room's Settings has "Open setup", which shows what is missing.
- **It is a bug.** [Open an issue](https://github.com/ghostnet-labs/orchy/issues), without anything private from your rooms. For a security problem, see [SECURITY.md](SECURITY.md).

## Remove it

`orchy --uninstall` stops orchy and removes it. These stay until you delete them yourself:

- your rooms, in `~/Library/Application Support/orchy`
- the virtual machines: `tart list` shows them, and `tart delete <name>` deletes one
- your key: `security delete-generic-password -s orchy-anthropic`

## How it is made

[AGENTS.md](AGENTS.md) is where to start working on the code, for people and agents alike. [PLAN.md](PLAN.md) says how orchy is meant to work and why, [LOG.md](LOG.md) has every decision in order, and [ROADMAP.md](ROADMAP.md) what is built. It is one person's project: suggestions are welcome, and may wait.

## Licence

[MIT](LICENSE). orchy downloads [Tart](https://github.com/openai/tart) and [Softnet](https://github.com/openai/softnet) for its virtual machines when you set them up; they come under their own licences. The licences of what is built into orchy are in the app, in `~/Applications/Orchy.app/Contents/Resources/Licenses.txt`.
