# Which questions go to the owner

Read by agents before they ask the owner something (the `iamhero-questions`
skill). One rule per line; quote the rule you used when you report a decision.

## Settled without the owner

- Order questions in a test matrix are settled by running the matrix.
- Which variant of a prompt, a query or a setting is better is settled by comparing them on the same samples.
- Speed questions are settled by measuring: a page or a page fragment against the 80 ms server budget, anything else by comparing the options.
- When one answer is clearly right, do it and report it.
- Between a quick workaround and the proper fix, take the proper fix; if it is large, split it into steps that each work.
- How a screen looks is settled by `docs/design-language.md` and `docs/mockups/`: build it, render it at phone and desktop width, and look at it.
- When two tiers or two levels of strictness could apply, take the stricter one.
- Statuses, claims, commits, reviews and hand-over follow the repository's rules.

## Always the owner

Also when two models agree. Ask with `owner_hands`: their permission.

- A new running cost or a higher spending limit.
- Deleting or rewriting production data that cannot be restored.
- What agents are allowed to do: a new permission, or a tool that changes project settings.
- A new or changed promise in `docs/dod/` that the task does not already state.
- Anything published outside: a release, a public page, a message to people.
