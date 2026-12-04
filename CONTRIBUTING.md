# Contributing

## License of contributions

Barney 2 is dual-licensed: AGPL-3.0 for the public, and a commercial license
for organizations that need it. To keep that possible, every contribution must
come with a **Contributor License Agreement (CLA)** that grants the maintainer
the right to license your contribution under both terms.

By opening a pull request you confirm that:

1. You wrote the contribution, or have the right to submit it.
2. You grant the maintainer a perpetual, worldwide, non-exclusive, royalty-free
   copyright and patent license to use, reproduce, modify and relicense your
   contribution, including under a commercial license.
3. You understand your contribution is public under AGPL-3.0.

If you cannot agree to this, please open an issue instead of a pull request so
the maintainer can implement the change themselves.

## Practical notes

- Run `go test ./...` and `bun web/src/md.test.mjs` before sending a patch.
- The dashboard's built assets in `web/dist/` are committed. Rebuild with
  `make build` so the embedded bundle stays in sync with `web/src/`.
- Keep one logical change per commit, and describe *why* in the body.
