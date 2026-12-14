# End-to-end tests

These tests run a real browser (headless Chrome/Chromium) against a real
`userd` binary. Each test file starts its own cisidm instance with a fresh
database on free ports (see `lib/server.mjs`). Passkeys are tested with a
virtual WebAuthn authenticator provided by Chrome.

They run in GitHub Actions on every push to `main` and on pull requests, see
`.github/workflows/tests.yml`.

## Running locally

Requirements: Go, Node.js >= 20.11 and Chrome or Chromium.

```sh
# 1. build the web UI (needs a token for the private npm packages)
(cd ui && GITHUB_TOKEN=... npm ci && npm run build)

# 2. build the binary under test (e2e/.bin/userd)
e2e/build-userd.sh

# 3. run the tests
cd e2e && npm ci && npm test
```

Run a single test with `node --test --test-name-pattern="sign up" tests/`.

Environment variables:

| Variable            | Default            | Description                              |
| ------------------- | ------------------ | ---------------------------------------- |
| `USERD_BIN`         | `e2e/.bin/userd`   | The userd binary under test              |
| `CHROME_PATH`       | auto-detected      | Chrome/Chromium executable               |
| `E2E_ARTIFACTS_DIR` | `e2e/.artifacts`   | Screenshots and logs of failed tests     |

When a test fails, a screenshot, the browser console (including all WebAuthn
calls) and the server log are written to the artifacts directory. In GitHub
Actions they are uploaded as the `e2e-artifacts` artifact.
