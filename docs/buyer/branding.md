# Your brand

The product name, logo, colours and themes come from one folder, `branding/`. Nothing else in the code
names the product or hard-codes its colours, so a rebrand is: edit `branding/`, regenerate, rebuild.

## Steps

1. Replace `branding/logo.png` with your logo (PNG or SVG, square, transparent background).
2. Edit `branding/brand.yaml` (fields below).
3. Optionally add or change themes in `branding/themes/`.
4. Regenerate and check the result locally:

   ```sh
   pnpm install
   pnpm brand        # validates brand.yaml and the themes, writes the generated files
   make dev          # look at it on http://localhost:5173
   ```

5. Deploy: the app image runs `pnpm brand` while it is built from source, so copy the changed
   `branding/` folder to the server, then rebuild and restart:

   ```sh
   docker compose --env-file deploy/versions.env --env-file .env -f deploy/docker-compose.yml build app
   docker compose --env-file deploy/versions.env --env-file .env -f deploy/docker-compose.yml up -d
   ```

`pnpm brand` stops with a clear message when a value is invalid, for example
`branding/brand.yaml: "seed" must be a #RRGGBB colour, got "blue"`.

## `brand.yaml`

```yaml
name: Acme Chat                   # product name shown in the apps; at most 40 characters
seed: "#2F6FDB"                   # your main colour; every theme derives its accent colours from it
logo: logo.png                    # path relative to branding/
email_from_name: Acme Chat        # sender name of emails, shown before the SMTP sender address
themes:
  default: harbor                 # theme for people who have not picked one
  enabled: [harbor, brand, paper] # themes people can choose from, in this order
```

| Field | Required | Notes |
|---|---|---|
| `name` | yes | Shown in the browser title, on the sign-in page and wherever the app text mentions the product. The **workspace** name (your company or team) is separate and set in **Admin → Workspace settings**. |
| `seed` | yes | `#RRGGBB`. Buttons, links, selection and mentions are generated from it, in light and dark mode. |
| `logo` | yes | PNG or SVG. |
| `email_from_name` | yes | Sender name of emails (invitations, password resets, sign-in codes), shown before the sender address. Takes effect when the server image is rebuilt. If `SMTP_FROM` already includes a name, for example `Acme IT <no-reply@example.com>`, that name is used instead. |
| `desktop`, `mobile` | yes | Used only by the commercial edition's apps. Leave them as they are otherwise. |
| `themes.default` | yes | Must be one of `themes.enabled`. |
| `themes.enabled` | yes | Theme ids (file names in `branding/themes/` without `.json`). |

Your domain is not part of the brand: set it as `APP_DOMAIN` in `.env` (see [Configuration](configuration.md)).

Optional files in `branding/`:

| File | Effect |
|---|---|
| `notify.wav` | Notification sound (16-bit PCM WAV, under 200 KB). Delete it for no sound; the sound setting is then hidden. |

## Themes

Each file in `branding/themes/` is one theme people can pick. Four ship with the product: `brand`
(sidebar in your brand colour), `graphite` (dark sidebar), `paper` (light, calm) and `compact` (denser
lists). A theme only states what differs from the defaults; everything else is derived from `seed`.

Example, `branding/themes/harbor.json`:

```json
{
  "$schema": "../theme.schema.json",
  "id": "harbor",
  "name": { "en": "Harbor", "zh-Hans": "港湾" },
  "radius": { "sm": 6, "lg": 10 },
  "avatar": "circle",
  "defaults": { "density": "comfortable", "mode": "light" },
  "light": { "side-bg": "brand(900)", "side-text": "#DCE6F5", "side-strong": "#FFFFFF", "side-selected": "mix(brand, side-bg, 40)" },
  "dark":  { "side-bg": "#10161F", "side-text": "#B8C2D0", "side-strong": "#FFFFFF", "side-selected": "mix(brand, side-bg, 35)" }
}
```

| Key | Meaning |
|---|---|
| `id` | Lowercase letters, digits and `-`; must match how it is listed in `themes.enabled`. |
| `name` | Display name per language; `en` is required. |
| `radius` | Corner radius in px: `sm` (0–24) for small controls, `lg` (0–32) for cards and dialogs. |
| `avatar` | `rounded` or `circle`. |
| `defaults` | Starting `density` (`comfortable` or `compact`) and `mode` (`light` or `dark`). People can change both. |
| `light`, `dark` | Colour overrides per mode (token names below). |
| `density` | Size overrides per density, in px, for example `{ "comfortable": { "row-h": "32px" } }`. Text is never smaller than 12 px. |

Colour values can be:

- a hex colour: `#1F2329`;
- a step of the scale generated from `seed`: `brand(50)` … `brand(950)` (steps 50, 100, 200 … 900, 950), or the neutral scale `gray(…)`;
- another token: `side-bg`;
- a mix of two values: `mix(brand, side-bg, 40)` is 40 % of the first and 60 % of the second.

Colour tokens: `bg`, `surface`, `surface-2`, `canvas`, `text`, `text-mute`, `border`, `border-strong`,
`brand`, `on-brand`, `brand-soft`, `brand-text`, `link`, `mention-bg`, `mention-text`, `mention-bar`,
`highlight`, `badge`, `on-badge`, `ok`, `warn`, `danger`, `code-bg`, `code-text`, and for the sidebar
`rail-bg`, `side-bg`, `side-border`, `side-surface`, `side-text`, `side-mute`, `side-strong`,
`side-selected`, `side-hover`, `side-accent`.

Readability is checked when you run `pnpm brand`. Where a colour does not reach the required contrast
(4.5:1 for text), it is lightened or darkened until it does, and you see a warning such as:

```
warning: theme "harbor" (light): adjusted "side-accent" to reach 3:1 on "side-bg"
```

Add `"$schema": "../theme.schema.json"` (as above) to get validation and completion in editors that
support JSON Schema.

## Things that are not part of the brand

- Text in the apps comes from `packages/i18n/locales/` (English and Simplified Chinese). It refers to
  the product as `{brand}`, which is filled in from `name`, so you do not need to change it for a rebrand.
- Replacing the illustrations or icons means changing the web client's code (see
  [Customization](customization.md)).
