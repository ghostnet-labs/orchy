# Security

Found a way to make orchy do what it shouldn't? Please report it privately: on GitHub, open this repository's **Security** tab and choose **Report a vulnerability**. Don't open an issue for it.

orchy is one person's project, so there is no promised response time and no bounty. Only the newest release gets fixes.

These are what it is meant to hold to, so breaking one is worth a report:

- Agents run commands only in a virtual machine, which reaches nothing but orchy and the hosts its person allowed.
- No API key, GitHub sign-in or other secret of the Mac enters a virtual machine, a log or an agent's context.
- Nothing is pushed, opened, bought or sent without the person's answer to a card that shows exactly what it is.
- orchy answers only on the Mac itself and, if its person turned that on, to their own Tailscale login. Approving from another device takes Face ID, Touch ID or the Mac's password.
