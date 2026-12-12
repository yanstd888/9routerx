---
bump: patch
---
fix(translator): repair Kiro tool-use/tool-result pairing before dispatch

Kiro rejects a transcript whose toolUse is not answered in the very next
turn, or whose toolResult answers nothing, with TOOL_USE_RESULT_MISMATCH.
The converted history is now repaired: an unanswered toolUse gets a
synthetic error result, stray results are dropped, a user turn is inserted
between two assistant turns, and the final turn is always a user turn
(placeholder when the conversation ends on an assistant reply). The
developer role is also folded into the user turn like system, instead of
being dropped by the switch.
