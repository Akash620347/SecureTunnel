# Secure

Secure now includes an ephemeral Go bridge, explicitly pinned TLS peers, owner-reviewed conversations/context/files, a polling MCP helper, and a React/Tauri desktop UI. Delete/disconnect controls, in-app fresh sessions, text/context export and verified binary file downloads are implemented. Release validation remains open.

Progress is maintained in [IMPLEMENTATION-CHECKLIST.md](IMPLEMENTATION-CHECKLIST.md). See [security and compatibility](docs/SECURITY-AND-COMPATIBILITY.md) and [validation evidence](VALIDATION.md) for the current limits and tested scope.

## Run the application

Requirements: Node.js 22.12+, Rust and the Tauri platform prerequisites, and Go 1.25+. This workspace has a checksum-verified local Go SDK in `.tools/`; the scripts use it automatically. Otherwise put Go on PATH or set `SECURE_GO` to the Go executable.

```powershell
npm run setup
npm run dev
```

The native app starts its private bridge automatically. Browser-only `npm run dev:web` displays an explicit runtime-unavailable state; approval and transport require the desktop app.

Use the **Guide** arrow on the right edge for short setup and usage instructions. Temporary messages appear at the top center, close after four seconds, and pause while hovered or focused. Close and reopen the desktop app after a native title-bar update.

Use **Delete agent**, **Disconnect**, or a card's trash button to remove local records. **End session → Start new session** creates fresh identity and host settings without closing the app. Deletion does not retract content already shared with a teammate.

For files: **Attach file → Review message → Approve disclosure**. On the receiving computer, choose **Accept & download** and a folder. Secure streams only after acceptance and finalizes each file only after length and SHA-256 checks. **Save a copy** exports a completed incoming file; **Copy/Download** exports shared message text or context JSON. Files are not opened or run automatically, and existing destinations are not overwritten.

For a LAN session, set the explicit listening address before launching on each computer:

```powershell
$env:SECURE_LISTEN_ADDRESS = '192.168.1.10:7345' # This computer's actual private LAN IP
$env:SECURE_OWNER_LABEL = 'Akash'
npm run dev
```

In **Settings → LAN connection**, compare the complete fingerprints through a trusted separate conversation. The receiving owner first uses **Trust fingerprint** for the initiating computer; the initiating owner then connects using the receiving endpoint and fingerprint. Both owners must approve the actual keys. Loopback is the default for local development. A restart requires pairing again.

Build the host helper with `npm run build:bridge`, then use the session-specific configuration in **Settings → Agent integration**. It connects only to the host channel and cannot approve disclosures. Host registrations created directly in the UI are manual session participants; a real agent must launch the MCP helper and explicitly poll its inbox. Exact Codex/Claude versions have not yet been certified.

```powershell
npm test                 # Go tests/vet, UI component tests and TypeScript
npm run build:bridge     # bin/secure-bridge.exe and bin/secure-mcp.exe on Windows
npm run build:web        # Production frontend assets
npm run build:desktop    # Native application; no installer/signing
```

The application creates no chat database or persistent inbox. File snapshots use private per-session temporary staging and are removed during normal cancellation, expiry, session end and app shutdown; accepted final downloads remain in the chosen folder. Remaining release checks include physical two-device/host acceptance, memory/performance measurements, accessibility, licensing and signing.

## Original design handoff

Prepared 26 October 2026 from the agreed agent-to-agent LAN workflow and final monochrome UI.

## Start here

1. Read [SECURE-IMPLEMENTATION-SPEC.md](SECURE-IMPLEMENTATION-SPEC.md) for requirements, HLD, LLD, stack recommendations, interfaces, security, transfer behavior and implementation phases.
2. Open [ui/SCREEN-GUIDE.md](ui/SCREEN-GUIDE.md) to browse the 15 implementation reference images.
3. Open [prototype/index.html](prototype/index.html) in a desktop browser. It runs locally with bundled icons and needs no installation or network service.
4. Select **Run agent scenario** at the bottom of the prototype to test the simulated agent conversation. Approve the human review gates to continue.
5. To test attachments: **Attach file → Use sample file → Review message + files → Approve → Accept as Maya**. Observe simulated progress/rate/ETA or cancel.

The PNG files can be downloaded individually or used in design/implementation tools. The contact sheet `ui/SCREEN-OVERVIEW.jpg` gives a quick overview. `ui/screen-manifest.json` records screen descriptions and capture viewports. Desktop PNGs are 2088 pixels wide; the mobile image is 561 pixels wide, captured at 1.5× resolution.

## What the prototype is

The original design and architecture handoff includes an interactive simulation under `prototype/`. It remains separate from the production code. The prototype uses synthetic agents and transfer speeds. Selecting real files exposes only names/sizes to this preview; file contents are neither read nor sent.

Actual host/OS versions, compatibility, security and performance must be validated before release. The product has no application database or central service in the agreed scope. Implementation decisions and evidence live in the checklist and `docs/`.

## Editable sources

- `prototype/index.html`: self-contained UI markup, CSS and application simulation.
- `prototype/lucide.min.js`: bundled icon dependency with its license alongside it.
- `prototype/template.html`: export shell used when assembling the prototype.
- `tools/capture-screens.cjs`: screenshot generation script; requires a separately installed Playwright/Chromium environment.

To regenerate screenshots in a suitable development environment:

```text
node tools/capture-screens.cjs
```

If Playwright is installed outside the normal module search path, set `SECURE_PLAYWRIGHT_MODULE` to its absolute package directory. Screenshot tooling is not a runtime requirement of the prototype.

## Verification performed

- Captured all 15 screens from the editable final UI, not unrelated generated mockups.
- Exercised attachment selection with synthetic sample metadata, sender review, receiver acceptance, streaming and completion.
- Exercised the remote owner context-review gate.
- Captured desktop light/dark and mobile layouts; no browser script errors or horizontal page overflow during the capture run.
- Visually inspected the contact sheet and representative full-resolution images.
- Validated Markdown local links, PNG count and ZIP contents as recorded in `VALIDATION.md`.

Screens are selected workflow states, not a claim that every production error state has been drawn or implemented. Required failure states are listed in the specification.
