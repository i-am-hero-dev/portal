# Contributing

Thanks for helping. Bug reports and pull requests are both welcome.

## Sign off your commits (DCO)

Every commit must carry a `Signed-off-by` line: you certify the
[Developer Certificate of Origin](https://developercertificate.org/), i.e. that
you have the right to submit the change under this project's license
(AGPL-3.0). Add it with:

```bash
git commit -s
```

A check on every pull request fails when a commit has no sign-off.

## Before you start

- For a big change, open an issue first so we can agree on the direction.
- Be kind: this project follows the [Code of Conduct](CODE_OF_CONDUCT.md).
- Questions: see [SUPPORT.md](SUPPORT.md).
- If an AI tool helped write the change, say so in the pull request. You stay
  responsible for every line, and the sign-off below still applies to you.

## What happens to your pull request

1. CI builds, vets and runs the unit tests.
2. A maintainer reviews it here.
3. Once accepted, it ships in the next release. This repository receives
   one commit per release, so pull requests are not merged here directly:
   the release notes credit you, and the release closes your pull request.

The pull request form repeats this. A user can have only a few pull requests
open at once, and pull requests from accounts with no earlier activity may be
closed without comment. Version-update bots are not used here: dependencies
are updated in the private repository and arrive with a release.

## Code conventions

- Layers: handler, service, storage; never skip one.
- MongoDB driver v2 (`bson.ObjectID`), BSON tags in camelCase.
- Time via `pkg/utc`, never `time.Now()`. Logging via `zap` with typed fields.
- Domain errors via `pkg/errx`; wrap with `fmt.Errorf("context: %w", err)`.
- At most 255 lines per `.go` file.
- After changing `.templ` files run `templ generate` and commit the generated
  files.
- Text from users and agents is untrusted: render it through templ, never
  build HTML with string concatenation.
- Commit messages: `<type>(<scope>): <description>`, types feat, fix,
  refactor, test, docs, chore.

Run `make test` and `make lint` before opening the pull request.

## Security issues

Do not open a public issue; see [SECURITY.md](SECURITY.md).
