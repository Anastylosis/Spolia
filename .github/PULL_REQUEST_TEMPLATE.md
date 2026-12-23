## What

<!-- One or two sentences: what does this change do? -->

## Why

<!-- The problem it solves or the behavior it fixes. Link issues. -->

## Checklist

- [ ] `make test` passes with no network: fixtures and `httptest` only
- [ ] `make lint` clean
- [ ] A site changed: checked with `make smoke-one SITE=<name>`, and docs/sites.md is right
- [ ] Docs updated if behavior changed (README, docs/)
