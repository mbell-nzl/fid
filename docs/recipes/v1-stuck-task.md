# V1: carry on a stuck task

## Setup

From fid's checkout, with Go and git installed, run:

```sh
go run ./cmd/fixtures/v1-stuck-task
```

This creates a disposable project. Have a current fid binary on PATH.
Open a fresh terminal and paste the setup line the fixture prints. It
selects the fixture's own user config and starting directory. Setup is
outside the timer.

## Goal and rules

A task is stuck; take control of it so that you could carry on its work.
Use only what fid shows you. Start the timer with your first command in
the fixture. You have under five minutes.

You are done when `fid show <task> --json` names you as its holder and the
builder's half-done work is intact: its branch still has the builder's
commit and its uncommitted edits. Stop the timer when you have control;
the final inspection can follow.

## Record and clean up

Record pass or fail, the elapsed time, the commands you used, and anything
that confused you. Record whether the commit and edits survived.

Leave the fixture directory and close its terminal. Then run the deletion
line the fixture printed. Everything it created is under that one
temporary directory.
