# orchy

A standing crew of AI agents, each on its own model, that coordinate work in rooms you can join, steer and leave running.

Each room has a crew and, usually, a repository. A Director takes your goals and splits them into tasks, an Engineer does them in a virtual machine that reaches nothing but orchy, and a Reviewer checks the result. You talk to them, see every step and what it costs, and approve anything that leaves your Mac, such as a pull request.

One Mac runs the rooms. Your other Macs and your phone open them from anywhere, over your own Tailscale network.

Agents are paid for by use, on your own API key. Every room, goal and agent has a spending limit that stops it, $20 a day for a new room. Agents make mistakes: read what a card shows before you approve it.

## Get it

You need a Mac with Apple silicon (macOS 26 or later for rooms that work on code), an Anthropic API key, and access to this repository.

**The first Mac.** Open [`bootstrap.sh`](bootstrap.sh) on GitHub in your browser, choose **Download raw file**, and run it in Terminal:

```sh
bash ~/Downloads/bootstrap.sh
```

It installs orchy and opens its setup in your browser, which goes through the rest one step at a time. Stop whenever you like; running it again goes on from there.

**Another Mac, for the same rooms.** On the first one, open a room's Settings and find "Your phone and other computers". It has one command to run on the other Mac. That Mac then gets the same app, notifications, menu bar item and commands, updates itself, and keeps copies of your rooms.

**A new Mac in place of the first.** Run `bootstrap.sh` on it and choose "Bring my rooms here". It takes them over from the old Mac, which then follows the new one. If the old one is gone, one of your other Macs puts its copy there.

## Use it

```sh
orchy --status                 # how every room is
orchy-tui                      # the rooms in your terminal
orchy queue <room> add "…"     # work for later
orchy --help
```

## How it is made

[PLAN.md](PLAN.md) has the idea and every decision in order, [ROADMAP.md](ROADMAP.md) what is built, and [AGENTS.md](AGENTS.md) how to work on the code. UI mockups are in [design/](design/README.md).

## Licence

[MIT](LICENSE). Found a security problem? See [SECURITY.md](SECURITY.md).

orchy downloads [Tart](https://github.com/openai/tart) and [Softnet](https://github.com/openai/softnet) for its virtual machines when you set them up; they come under their own licences. The licences of what is built into orchy are in the app, in `~/Applications/Orchy.app/Contents/Resources/Licenses.txt`.
