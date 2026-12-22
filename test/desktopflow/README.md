# Deterministic Desktop renderer smoke (Linux)

Run `task gui/test/desktop-flow` to prepare the production Desktop bundle and
Playwright Chromium and replay the fixture. When CI has already restored
`web/dist`, the frontend task reuses that bundle. As with the accessibility
tests, `ENBU_A11Y_CHROMIUM` can point to an already installed Chromium.

This runs the production Desktop renderer against real enbu Go RPC with local
storage and a private temporary vault containing only generated fixture
keys. The host transport and local storage address are test fixtures, not
part of any release build. No signed-in account or external store is used.
The browser and Go process both restart in each sequence. No native window,
folder dialog, installer, or screenshot comparison is tested here.

The two fixed branches choose the draft or current file for the same-key
conflict. They check that conflict review preserves the working file and
shared storage, an explicit save produces an exact local CRLF copy, and
applying and sending it produces ordered version history and exact restore
bytes. Browser execution is bounded to 90 seconds after fixture compilation.
