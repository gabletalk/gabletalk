# Web client dependencies

Only MIT / BSD / ISC / Apache-2.0 (and OFL for the font) may be shipped. Versions are pinned by `pnpm-lock.yaml`.

## Runtime (in the browser bundle)

| Package | Version | License | Purpose |
|---|---|---|---|
| react, react-dom | 19.x | MIT | UI |
| react-router-dom | 7.x | MIT | Routing |
| markdown-it | 14.x | MIT | Message Markdown (HTML disabled, safe link protocols only) |
| highlight.js | 11.x | BSD-3-Clause | Code block highlighting (core + a few languages) |
| remixicon | 4.8.0 (exact) | Apache-2.0 | Icons. Only the path data of the icons listed in `scripts/gen-icons.mjs` is copied into `src/components/icons.generated.ts`; the package itself is not imported at runtime. Do not upgrade: 4.9.0 and later use the custom "Remix Icon License v1.0", which has not been reviewed. License copy shipped as `public/remixicon-LICENSE.txt`. |
| Inter (latin subset, `public/inter-latin.woff2`) | 4.x | SIL OFL 1.1 (`public/inter-OFL.txt`) | Typeface |
| @app/client-sdk, @app/i18n | workspace | project | Realtime/REST SDK, shared language packs |

## Build and test only (not shipped)

vite, @vitejs/plugin-react, typescript, vitest, jsdom, @testing-library/* (all MIT).

## Notes

- Add every new runtime dependency here and to `THIRD_PARTY_LICENSES.md` after checking its license with `node scripts/licenses/check.mjs` (rules in `scripts/licenses/classify.mjs`).
- The in-app "Open-source licenses" page reads `src/lib/licenses.ts`; keep it in sync with this table.
