# internal/task — rules for this domain

## Owner questions (`QuestionInput`, `ask_owner`)

Any code that puts a question to the owner (tier prediction, task review, a new
asker in another package) and the agents calling `ask_owner` follow these:

- **One question = one decision with a short answer.** A proposal with several
  parts (a split into subtasks, a list of changes, options per item) becomes
  several questions, one per part, each with its own short recommended answer.
  Never one question whose recommended answer is a paragraph or a list: the
  owner answers on a phone and cannot read it or accept only some of the parts.
- **Questions are about the task's business logic** (what to build, which behaviour, a trade-off). Process and housekeeping (statuses, claims, hand-over, moving a task nobody holds back to todo) follow the CLAUDE.md rules and are done and reported, never asked. A tool or rule iamhero lacks for it goes to `send_feedback`. A question goes on the task it is about.
- **An agent's question carries its evidence:** `ask_owner` refuses one without `tried` (what was checked first), `recommended` and `why`; only a question that records an answer given in the chat is exempt. It also needs `positions` (the comments of two models that disagree) or `owner_hands` (what only the owner can give: a secret, an account, money or access, never a shell command; after the yes a session does the step); with `answer` and `positions` it records what the models agreed on, and nobody is asked. Questions created by code are not checked, but give them a `Why` and a `Recommended` too.
- **`owner_hands` has a `kind`** (`model.OwnerKinds`, `model.AgreedKinds`): a `permission` within the project, an `exception` to a scenario and an `install` on the CI machine are settled by two models that agree, and the task never waits for them. The kind is a field; never read it from the words of a question.
- **Decide instead of asking when one answer is clearly safe** (e.g. take the
  stricter tier). A question is for what only the owner can decide.
- **Check the longest realistic text** in the question view at phone width
  before calling a feature that asks done.
- An answer the system cannot apply (the task moved on, the proposal is stale)
  must say so on the question, not only in the log.
