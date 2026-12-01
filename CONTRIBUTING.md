# Contributing to metacubexd

Thanks for helping improve metacubexd. Keep changes focused, explain the user
impact, and include the checks you ran.

Security vulnerabilities must not be reported in a public issue, discussion,
or pull request. Follow the [security policy](.github/SECURITY.md) instead.

## Prerequisites and setup

- Node.js 24 (see [`.node-version`](.node-version))
- Corepack with pnpm 10.34.1 (see the `packageManager` field in
  [`package.json`](package.json))
- Platform tooling required by the package you are changing

```shell
corepack enable
pnpm install
```

This repository is a pnpm workspace with four main packages:

| Package          | Responsibility                                                |
| ---------------- | ------------------------------------------------------------- |
| `packages/ui`    | Nuxt dashboard and static panel            |
| `packages/agent` | Shared mihomo lifecycle and profile-management logic          |

Read [CONTEXT.md](CONTEXT.md) for the system boundaries. UI work should also
follow [PRODUCT.md](packages/ui/PRODUCT.md) and
[DESIGN.md](packages/ui/DESIGN.md). Agent behavior and its HTTP contract are
documented in [MANUAL.md](packages/agent/MANUAL.md).

## Develop and build

Run commands from the repository root unless noted otherwise.

| Scope   | Develop            | Build                |
| ------- | ------------------ | -------------------- |
| UI      | `pnpm dev`         | `pnpm build:ui`      |

`pnpm build` builds the UI.

## Tests and checks

Run the checks relevant to every package you changed. Before opening a pull
request, also run the workspace-wide static checks when practical:

```shell
pnpm typecheck
pnpm lint
```

`pnpm lint` currently runs the UI linter with `--fix`; inspect its changes
before staging them.

Package tests are intentionally explicit:

```shell
pnpm --filter @metacubexd/ui test:unit
pnpm --filter @metacubexd/ui test:e2e
pnpm --filter @metacubexd/config-editor test
pnpm --filter @metacubexd/agent test
```

UI end-to-end tests require Playwright's Chromium binary:

```shell
pnpm --filter @metacubexd/ui exec playwright install chromium
```

If a check is not applicable or cannot run on your platform, state that clearly
in the pull request. Do not imply that unrun checks passed.

## Documentation and translations

- Update the README and package documentation when behavior, configuration,
  architecture, or deployment changes.
- Keep the seven locale files in `packages/ui/i18n/locales` aligned when adding
  or changing user-facing text.
- Update screenshots when the visible UI materially changes.
- Never put tokens, subscription URLs, profile contents, private keys, or other
  credentials in fixtures, logs, screenshots, issues, or pull requests.

Markdown files can be checked with the repository's Prettier installation:

```shell
pnpm exec prettier --check README.md CONTRIBUTING.md .github/SECURITY.md
```

## Commits and pull requests

Use focused [Conventional Commits](https://www.conventionalcommits.org/) such
as `fix(ui): quote Windows proxy paths` or
`docs: clarify server authentication`. Avoid committing generated build output.
Only change `pnpm-lock.yaml` when dependencies or their resolution changed.

Every pull request should include:

- A concise description of the problem and solution.
- A linked issue when one exists.
- Tests and manual checks performed, including OS and architecture.
- Before-and-after screenshots or recordings for visible UI changes.
- Compatibility, migration, permission, and security implications.
