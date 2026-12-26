---
title: AI Agents
sidebar_position: 11
---

# AI Agent Integration

Coding agents such as Claude Code can send email for you through Matcha. They use the same [`matcha send`](./CLI.md#matcha-send) command you'd use in a script, so there's nothing to connect or sign in to.

## Prerequisites

You need at least one account in Matcha. If you don't have one yet, run `matcha` and set it up. The agent never sees your password, since Matcha gets it from the keyring or your [password command](./PassCmd.md) by itself.

## How It Works

The agent puts together a command and runs it:

```bash
matcha send --to alice@example.com --subject "Meeting notes" --body "Here are the notes from today."
```

Matcha then sends the email from the account in `--from`, or from your first account if that's missing. It turns Markdown into HTML, attaches files, and signs or encrypts the email if you asked for that. When it's done, it saves a copy in your Sent folder and tells the agent whether it worked.

Long texts can be piped in with `--body -`. The [CLI page](./CLI.md#matcha-send) lists the other options.

## The send-email skill

Agents that support skills can learn all this from the one in our repository, in `SKILLS/send-email/`. It explains the command and its options, and tells the agent to *check with you before it sends anything*.

### Installing the Skill Globally for Claude Code

Clone the Matcha repository and link the skill into your Claude Code directory. Replace `/path/to/matcha` with the place you cloned it to:

```bash
mkdir -p ~/.claude/skills
ln -s /path/to/matcha/SKILLS/send-email ~/.claude/skills/send-email
```

It's then available in all of your projects.

### Usage

Ask for what you want in your own words, for example:

> Send an email to alice@example.com about the project deadline

> Email the team the weekly report from my work account

> Send bob the meeting notes with the slides attached

The agent shows you the command first and runs it once you agree.

## Scripting and Automation

`matcha send` doesn't care who runs it, so it's just as useful without an agent.

This cron job sends a report every morning at 9:

```bash
0 9 * * * cat /tmp/daily-report.md | matcha send --to team@company.com --subject "Daily Report" --body -
```

This git hook tells a reviewer about a new commit:

```bash
#!/bin/sh
matcha send --to reviewer@company.com --subject "New commit pushed" \
  --body "A new commit was pushed to the repository."
```

And this could be the last step of a deployment:

```bash
matcha send --to devops@company.com --subject "Deploy complete" \
  --body "Version $VERSION deployed to production." --signature=false
```
