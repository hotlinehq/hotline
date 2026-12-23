# The control plane's browser app

The pages of [the control plane](../hotline-control-plane/README.md): logging in, the integrations of an organization and the apis of vendors they use, its proxies, adding one, their proxy configs with the versions of them, the tokens they connect with, its specs with their versions, their documentation and what changed between two of them, its users and invitations, its API keys, and the organizations themselves for the server admin. It uses the [admin API](https://hotlinehq.github.io/hotline/reference/control-plane-api/) and nothing else, so a script can do whatever a page does. Why it is built this way: [docs/decisions/control-plane.md](../../docs/decisions/control-plane.md), decision 26.

## Trying it

It needs Node.js 22 and Go. At the top of the repository:

```
make app-demo
```

Then open http://127.0.0.1:8090. The program prints the email and the password to log in with. Everything is in memory, with a few sample integrations, proxies, proxy configs and specs.

To see changes at once, leave that running and start `npm run dev` in this folder.

## Changing it

- `npm run types` makes `src/api.gen.ts` from the API's OpenAPI file. Run it when that file changes; CI fails when they differ.
- `npm run check` checks the types, the rules of the linter and the format. `npm run format` fixes the format.
- `make app-test`, at the top, runs these checks and the tests, which use the built app in a real browser. Get that once with `npx playwright install chromium`.
- `make app` builds the app into `../hotline-control-plane/internal/browserapp/dist`, where `go build` takes it from. What it builds is not committed.

## Rules

- TypeScript with every strict check on. No `any`, no `as` that claims a type, no `!`. What the control plane answers is unknown until `src/read.ts` has read it.
- Small components of our own, in `src/parts.tsx`, with the look of [OpenBridge](https://www.openbridge.no) and none of its code. React is the only library, next to Redoc for the documentation of a spec.
- The login, an invitation and a new password are `login.html` and `src/login.ts`, with no React, so that they load at once. A test fails when their scripts get big.
- That documentation is `documentation.html` and `src/documentation.tsx`, shown in a frame that is closed off from the app. The app sends it the text of the spec: decision 31.
- Each test has an organization of its own, and drives the app in the words of its users: see `tests/sut.ts`.
