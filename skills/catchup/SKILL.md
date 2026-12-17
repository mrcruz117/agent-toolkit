---
name: catchup
description: Catch the user up on what changed since their last message, and what waits on them. Use for /catchup.
disable-model-invocation: true
---

# Catchup

The user read the chat up to their last message and nothing after. Notifications and subagent reports aren't their messages. Read-only: check the current state of everything this chat touched, change nothing.

Reply:
1. What waits on them, or "nothing".
2. What happened, under 100 words: one line per thing they asked for, with its outcome and whether it's done, running, failed or unchecked. A picture where it explains faster than words.
3. Each call only they can make: the call, your pick, why, the risk. Enough to decide from the reply alone. None waiting → say so.

Plain words, like telling a friend. No hashes, paths or jargon unless they need it to act. Never mark something done that still waits on them. Concise and notes-like.
