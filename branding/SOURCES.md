# Brand asset sources

| File | Source | Date |
|---|---|---|
| `logo.png` (256 px), `app-icon.png` (1024 px) | Generated with the image generation tool of the OpenAI Codex CLI (0.167.0) from a text-only prompt (no reference images): an original app icon for a team chat app, explicitly not resembling any existing product. Concept: two overlapping roof beams forming a shared loft. Corners cut to transparent (rounded rectangle, radius 22.4 %); `logo.png` is a downscaled copy. | 2026-12-13 |
| `tray-template.svg` | Drawn by hand for this project (a solid house with a second roof line behind it, after the app icon); original. | 2026-12-13 |
| `notify.wav` | Synthesized by `scripts/brand/src/sound.ts` (two sine tones, A5 then D6, with an exponential fade); original and reproducible with `pnpm --filter @app/brand sound`. Optional: delete it and the apps play no sound and hide the sound setting. | 2026-12-13 |
| Empty-state illustrations (`apps/web/src/components/Illustration.tsx`) | Drawn for this project as SVG line art (search, all caught up, offline, empty box); original. Coloured only with theme tokens. | 2026-12-13 |

Rights in AI-generated images under the provider's terms: **not verified**. Check before release (LICENSE_AUDIT §7, item 8).
Buyers replace these files with their own when rebranding (see `brand.yaml`).
