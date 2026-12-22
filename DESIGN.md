---
name: caravana console
description: A dense instrument panel for a small fleet of apps on Nomad, dark by default with a light variant of the same ramp. Calm when everything is fine, impossible to miss when something isn't.
colors:
  unlit-panel: "oklch(0.165 0.006 255)"
  panel-face: "oklch(0.195 0.007 255)"
  raised-control: "oklch(0.225 0.008 255)"
  lit-control: "oklch(0.260 0.009 255)"
  hairline: "oklch(0.275 0.009 255)"
  control-edge: "oklch(0.340 0.010 255)"
  strong-edge: "oklch(0.440 0.012 255)"
  readout-white: "oklch(0.955 0.004 255)"
  body-text: "oklch(0.810 0.008 255)"
  label-text: "oklch(0.680 0.010 255)"
  dim-mark: "oklch(0.500 0.010 255)"
  signal-blue: "oklch(0.76 0.12 245)"
  signal-blue-ground: "oklch(0.27 0.05 245)"
  signal-blue-edge: "oklch(0.44 0.08 245)"
  transit-lilac: "oklch(0.84 0.09 300)"
  transit-lilac-ground: "oklch(0.28 0.045 300)"
  transit-lilac-edge: "oklch(0.46 0.07 300)"
  caution-amber: "oklch(0.90 0.13 88)"
  caution-amber-ground: "oklch(0.29 0.05 88)"
  caution-amber-edge: "oklch(0.50 0.08 88)"
  fault-ember: "oklch(0.68 0.17 40)"
  fault-ember-ground: "oklch(0.27 0.06 40)"
  fault-ember-edge: "oklch(0.46 0.10 40)"
  primary-press: "oklch(0.88 0.006 255)"
  danger-press: "oklch(0.31 0.07 40)"
  # The light theme (feature 028): the same names, the light side of each token.
  unlit-panel-light: "oklch(0.968 0.004 255)"
  panel-face-light: "oklch(0.995 0.002 255)"
  raised-control-light: "oklch(0.952 0.005 255)"
  lit-control-light: "oklch(0.922 0.007 255)"
  hairline-light: "oklch(0.905 0.006 255)"
  control-edge-light: "oklch(0.835 0.008 255)"
  strong-edge-light: "oklch(0.700 0.010 255)"
  readout-ink: "oklch(0.215 0.010 255)"
  body-text-light: "oklch(0.360 0.012 255)"
  label-text-light: "oklch(0.475 0.012 255)"
  dim-mark-light: "oklch(0.640 0.010 255)"
  signal-blue-light: "oklch(0.505 0.135 250)"
  signal-blue-ground-light: "oklch(0.952 0.022 245)"
  signal-blue-edge-light: "oklch(0.800 0.060 245)"
  transit-lilac-light: "oklch(0.525 0.130 300)"
  transit-lilac-ground-light: "oklch(0.955 0.022 300)"
  transit-lilac-edge-light: "oklch(0.810 0.060 300)"
  caution-amber-light: "oklch(0.510 0.108 75)"
  caution-amber-ground-light: "oklch(0.962 0.040 88)"
  caution-amber-edge-light: "oklch(0.830 0.085 85)"
  fault-ember-light: "oklch(0.530 0.165 38)"
  fault-ember-ground-light: "oklch(0.952 0.022 40)"
  fault-ember-edge-light: "oklch(0.800 0.075 40)"
  primary-light: "oklch(0.255 0.012 255)"
  primary-press-light: "oklch(0.330 0.014 255)"
  danger-press-light: "oklch(0.925 0.035 40)"
typography:
  headline:
    fontFamily: "IBM Plex Sans, ui-sans-serif, system-ui, sans-serif"
    fontSize: "30px"
    fontWeight: 400
    lineHeight: 1.2
  title:
    fontFamily: "IBM Plex Sans, ui-sans-serif, system-ui, sans-serif"
    fontSize: "18px"
    fontWeight: 500
    lineHeight: 1.35
  lede:
    fontFamily: "IBM Plex Sans, ui-sans-serif, system-ui, sans-serif"
    fontSize: "15px"
    fontWeight: 400
    lineHeight: 1.5
  body:
    fontFamily: "IBM Plex Sans, ui-sans-serif, system-ui, sans-serif"
    fontSize: "14px"
    fontWeight: 400
    lineHeight: 1.35
  label:
    fontFamily: "IBM Plex Mono, ui-monospace, SF Mono, Menlo, monospace"
    fontSize: "12px"
    fontWeight: 500
    lineHeight: 1
    letterSpacing: "0.06em"
  data:
    fontFamily: "IBM Plex Mono, ui-monospace, SF Mono, Menlo, monospace"
    fontSize: "13px"
    fontWeight: 400
    lineHeight: 1.35
    fontFeature: "\"tnum\" 1"
  metric:
    fontFamily: "IBM Plex Mono, ui-monospace, SF Mono, Menlo, monospace"
    fontSize: "24px"
    fontWeight: 500
    lineHeight: 1
    fontFeature: "\"tnum\" 1"
  wordmark:
    fontFamily: "IBM Plex Mono, ui-monospace, SF Mono, Menlo, monospace"
    fontSize: "20px"
    fontWeight: 600
    lineHeight: 1
    letterSpacing: "-0.01em"
rounded:
  xs: "2px"
  sm: "4px"
  md: "6px"
spacing:
  "1": "2px"
  "2": "4px"
  "3": "8px"
  "4": "10px"
  "5": "16px"
  "6": "20px"
  "7": "26px"
  "8": "32px"
  "9": "40px"
  "10": "60px"
components:
  button-primary:
    backgroundColor: "{colors.readout-white}"
    textColor: "{colors.unlit-panel}"
    typography: "{typography.body}"
    rounded: "{rounded.sm}"
    padding: "0 14px"
    height: "36px"
  button-primary-hover:
    backgroundColor: "{colors.primary-press}"
  button-secondary:
    backgroundColor: "{colors.raised-control}"
    textColor: "{colors.readout-white}"
    typography: "{typography.body}"
    rounded: "{rounded.sm}"
    padding: "0 14px"
    height: "36px"
  button-secondary-hover:
    backgroundColor: "{colors.lit-control}"
  button-ghost:
    backgroundColor: "transparent"
    textColor: "{colors.body-text}"
    rounded: "{rounded.sm}"
    padding: "0 10px"
    height: "28px"
  button-ghost-hover:
    backgroundColor: "{colors.lit-control}"
    textColor: "{colors.readout-white}"
  button-danger:
    backgroundColor: "{colors.fault-ember-ground}"
    textColor: "{colors.fault-ember}"
    rounded: "{rounded.sm}"
    padding: "0 14px"
    height: "36px"
  button-danger-hover:
    backgroundColor: "{colors.danger-press}"
  input:
    backgroundColor: "{colors.raised-control}"
    textColor: "{colors.readout-white}"
    typography: "{typography.data}"
    rounded: "{rounded.sm}"
    padding: "0 12px"
    height: "32px"
  input-sign-in:
    backgroundColor: "{colors.panel-face}"
    textColor: "{colors.readout-white}"
    typography: "{typography.data}"
    rounded: "{rounded.sm}"
    padding: "0 12px"
    height: "42px"
  logo-mark:
    textColor: "{colors.readout-white}"
    height: "32px"
  command-block:
    backgroundColor: "{colors.raised-control}"
    textColor: "{colors.readout-white}"
    typography: "{typography.data}"
    rounded: "{rounded.sm}"
    padding: "8px 12px"
  notice:
    textColor: "{colors.readout-white}"
    typography: "{typography.body}"
  panel:
    backgroundColor: "{colors.panel-face}"
    rounded: "{rounded.md}"
  status-pill-healthy:
    backgroundColor: "{colors.signal-blue-ground}"
    textColor: "{colors.signal-blue}"
    typography: "{typography.data}"
    rounded: "{rounded.xs}"
    padding: "0 8px"
    height: "22px"
  status-pill-rolling:
    backgroundColor: "{colors.transit-lilac-ground}"
    textColor: "{colors.transit-lilac}"
    rounded: "{rounded.xs}"
    height: "22px"
  status-pill-warning:
    backgroundColor: "{colors.caution-amber-ground}"
    textColor: "{colors.caution-amber}"
    rounded: "{rounded.xs}"
    height: "22px"
  status-pill-failed:
    backgroundColor: "{colors.fault-ember-ground}"
    textColor: "{colors.fault-ember}"
    rounded: "{rounded.xs}"
    height: "22px"
  status-pill-idle:
    backgroundColor: "{colors.raised-control}"
    textColor: "{colors.label-text}"
    rounded: "{rounded.xs}"
    height: "22px"
  status-pill-quiet:
    backgroundColor: "transparent"
    typography: "{typography.data}"
    padding: "0"
    height: "22px"
  tab:
    textColor: "{colors.label-text}"
    height: "46px"
  tab-active:
    textColor: "{colors.readout-white}"
  sidebar:
    backgroundColor: "{colors.unlit-panel}"
    width: "248px"
  top-bar:
    backgroundColor: "{colors.unlit-panel}"
    height: "52px"
  confirm-body:
    backgroundColor: "{colors.raised-control}"
    textColor: "{colors.readout-white}"
    typography: "{typography.body}"
    rounded: "{rounded.sm}"
    padding: "14px 16px"
---

# Design System: caravana console

<!-- Source: the shipped CSS of features 006 and 007 (internal/ui/style/theme.css and input.css,
built into internal/ui/static/app.css by tools/ui-css.sh), the templates in internal/ui/templates
and internal/ui/static/js/console.js. It started from the Claude Design handoff "caravana console",
Handoff 2, 2026-10-04 (local only, in the gitignored design/console/), and keeps the handoff's
tokens 1:1. Two handoff values changed when it was built: the label is 12px, not 11px, and the
live-dot ping runs once, not forever. Pages built: /login, /settings, /apps, /apps/new and the four
tabs of /apps/{id}. The handoff's Developer/Operator switch, org and project levels, capacity meters,
the Switch control and the activity feed's drop-in are not built, so they are not recorded here. -->

## Overview

**Creative North Star: "The Quiet Instrument Panel"**

The console is an instrument panel for a small fleet of apps on one or a few VMs. When things are
fine it stays quiet, almost dull: one cool neutral ramp, hairline panels, mono readouts that
don't move. When something needs a human, that one thing lights up in a color it doesn't share
with anything else, with a shape you can read without seeing color, and a plain sentence next to
it. Every surface is either a readout or a control, and nothing is decoration.

The density belongs to a tool someone glances at between other work. Rows sit tight, panels are
flat, numbers sit in mono so they line up and so it's obvious they're real values, not prose.
The voice of the screen is a single headline sentence about the present. The raw Nomad truth sits
underneath it in small mono detail lines, there for anyone who wants it.

Confirmed rejections from the handoff: not a Dokploy look-alike, not a gradient "AI dashboard",
not a Grafana wall of charts. An earlier light "field notebook" direction was tried and turned
down. The information architecture survived, the look didn't. The light theme (feature 028) is not
that direction: it is this look's own ramp inverted, with the same rules, for daylight, a projector or
an owner who prefers it.

**Key Characteristics:**
- Cool neutral ground (hue 255, chroma ≤ 0.012), dark by default with a light variant of the same
  ramp, depth from lightness steps, never shadow.
- Status is the only color, and every status pairs a shape with its color.
- IBM Plex Sans for sentences, IBM Plex Mono for anything Nomad-real.
- Flat hairline panels, small radii, no gradients.
- Motion only when an event arrives, and only once.

## Colors

One near-colorless steel ramp for everything structural, and four status colors kept for status
alone. Every color is a token in `theme.css` with a light and a dark value, `light-dark(<light>, <dark>)`,
and `:root`'s `color-scheme` picks the side: dark unless the browser prefers light, and a forced choice
(Settings › This browser › Appearance, the cookie `caravana_theme`, `data-cv-theme` on `<html>`) wins
either way. The names below describe roles, so they are the same in both themes; each gives its dark value
first and its light value second. The light values were computed, not eyeballed
(`specs/028-light-theme/contracts/cr.py`), and `theme_test.go` recomputes their ratios.

### Primary
- **Readout White** (oklch 0.955 0.004 255), and in light **Readout Ink** (0.215 0.010 255) for text
  and (0.255 0.012 255) for the button, with near-white text (0.985 0.003 255) on it: primary text, and
  the fill of the primary button. The main action keeps the most contrast with its ground: "lit" in
  dark, "inked" in light, never colored. caravana has no brand hue.

### Neutral
- **Unlit Panel** (oklch 0.165 0.006 255 · light 0.968 0.004 255): the page ground, behind everything.
- **Panel Face** (0.195 0.007 255 · light 0.995 0.002 255): panels, the Menu panel. In light it is the
  brightest surface on the page.
- **Raised Control** (0.225 0.008 255 · light 0.952 0.005 255): inputs, chips, secondary buttons, table
  headers, row hover inside a panel.
- **Lit Control** (0.260 0.009 255 · light 0.922 0.007 255): hover on raised controls, selected rows,
  ghost-button hover.
- **Hairline** (0.275 0.009 255 · light 0.905 0.006 255): panel borders and row dividers.
- **Control Edge** (0.340 0.010 255 · light 0.835 0.008 255): input and button borders, overlay rims.
- **Strong Edge** (0.440 0.012 255 · light 0.700 0.010 255): the border of a hovered control, and link
  underlines.
- **Body Text** (0.810 0.008 255 · light 0.360 0.012 255): ordinary text.
- **Label Text** (0.680 0.010 255 · light 0.475 0.012 255): section labels, mono detail lines,
  timestamps. It stays at or above 4.5:1 on every ground in both themes (5.3:1 at the least, on Lit Control
  in light), so a label is legal text everywhere.
- **Dim Mark** (0.500 0.010 255 · light 0.640 0.010 255): marks that aren't text (dashed edges,
  hatching, separators) and a disabled control's text. It is about 3.3:1 against the panel in both
  themes, so it never carries meaning on its own and never sets text that is meant to be read (see the
  No-Dim-Text Rule).

The light ramp keeps the dark ramp's text ratios step for step (on the panel: Readout 16.0 and 17.3,
Body 10.1 and 10.7, Label 6.35 and 6.58, Dim 3.05 and 3.31).

### Status
Each status has a full-strength color, a tinted ground and an edge. In dark they differ in lightness as
well as hue (failed 0.68 < healthy 0.76 < rolling 0.84 < warning 0.90), so they still separate in
grayscale and for people with color vision deficiency. In light all four must sit near 0.51 to 0.53 to
reach 4.5:1 as text on every ground (the pill's 12px mono word, and the mark, which needs only 3:1), so
grayscale no longer separates them there: the shape does (the Shape-and-Color Rule).
- **Signal Blue** (oklch 0.76 0.12 245 · light 0.505 0.135 250; ground 0.27 0.05 245 · 0.952 0.022 245;
  edge 0.44 0.08 245 · 0.800 0.060 245), healthy ●. It's also the focus ring (at 55% in dark, full
  strength in light, where 55% would be 1.8:1 on white), the current sidebar item's bar and the live-tick
  flash (at 16%, 12% in light). Healthy is blue, not green.
- **Transit Lilac** (0.84 0.09 300 · light 0.525 0.130 300; ground 0.28 0.045 300 · 0.955 0.022 300;
  edge 0.46 0.07 300 · 0.810 0.060 300), rolling ◐: a deploy in progress, a copy starting or draining.
- **Caution Amber** (0.90 0.13 88 · light 0.510 0.108 75, a dark amber toward ochre, since the dark
  theme's amber is unreadable on white; ground 0.29 0.05 88 · 0.962 0.040 88; edge 0.50 0.08 88 ·
  0.830 0.085 85), warning ◆: a human should look soon: a restarted copy's count, a deploy warning, the
  Reconnecting indicator.
- **Fault Ember** (0.68 0.17 40 · light 0.530 0.165 38; ground 0.27 0.06 40 · 0.952 0.022 40; edge
  0.46 0.10 40 · 0.800 0.075 40), failed ■: something is broken or was reverted. It's an orange-red,
  deliberately not a pure red.

Every status color reaches 4.5:1 as text on every ground and on its own tinted ground in both themes;
`TestThemeContrast` keeps it so. The washes a row takes (an error row, a deploy row, a fresh row, the
anchor row) and the hatch fill are tokens too (`--color-failed-wash`, `-rolling-wash`, `-fresh-wash`,
`-anchor-wash`, `-hatch-fill`, each with a hover where one exists), a status or text color at low
strength in both themes.

### Named Rules
**The Shape-and-Color Rule.** Status is never color alone. Every status shows its mark next to
its color: ● healthy, ◐ rolling, ◆ warning, ■ failed, ○ idle. Hide the color and the status must
still read. A mark is 7px, in pills and rows alike; the warning diamond is a 5.46px square turned
45°, with a 0.77px margin (0.78 and 0.11 of 7), so it fills the same box. A tab's mark is 6px,
by the same ratios. In light, the four status colours sit close in lightness (0.51 to 0.53), so
greyscale doesn't separate them; the shape always does.

**The Status-Only Color Rule.** The four status hues mean status and nothing else. Buttons, links,
tabs and decoration stay neutral. When a screen is fully healthy, the only color on it is Signal
Blue on the status marks.

**The No-Dim-Text Rule.** Text is never Dim Mark (fg-4). Axis times, captions,
the "—" of a value that doesn't exist, timestamps and counts are Label Text (fg-3) at the least; fg-4 is for
marks that are not read: dashed edges, hatching, tick separators, the ring of an empty state. fg-4 is about
3.3:1 against a panel, below the 4.5:1 that text needs, and "quiet" is made by size and position, not by
dimming below legibility. A new surface that wants a dimmer text takes fg-3. Every older surface was brought
in line with 025: the deploy strip's ends, the Settings nav counts, the token label, the Schedules cron line
and "not scheduled", and on Logs the rail's copy counts, "(gone)", "times in UTC" and the copy id. The
breadcrumb's "/" stays fg-4: it is a separator mark, `aria-hidden`, not text a reader needs.

**The Flat Ground Rule.** No gradients anywhere. The one exception is the hard-stop half fill of the
rolling mark, which is a shape, not a blend.

**The Token-Only Color Rule.** Every colour is a token in `theme.css` with a dark and a light value. A
class reads tokens; it never writes `oklch()`, `#hex` or `rgb()`. Exceptions, named: the alpha masks
(`#000` in `mask-image`, the Settings nav and the logs rail fades, which are the same in both themes) and
the terminal's palette in `terminal.js` (xterm.js takes hex, not CSS variables). The terminal stays dark in
both themes: programs write their colours for a dark terminal, and a terminal is a device set into the
page, not a surface of the console; its box keeps the dark ground (`--color-terminal`) inside a Control
Edge frame. `TestNoColorOutsideTokens` keeps the rule.

## Typography

**Body Font:** IBM Plex Sans (with ui-sans-serif, system-ui)
**Data Font:** IBM Plex Mono (with ui-monospace, SF Mono, Menlo)

**Character:** two cuts of one family, so sentences and readouts sit together without fighting.
Sans is how caravana talks; mono is what Nomad reported.

### Hierarchy
- **Headline** (400, 30px, 1.2; 24px under 640px): the page h1, written as the sentence about the
  present ("1 app needs you: whoami has a failed deploy. 2 apps healthy."). It's regular weight.
  The size carries it, not boldness.
- **Lede** (400, 15px, 1.5): the one-line description under the headline, in Body Text.
- **Title** (500, 18px, 1.35): panel titles.
- **Body** (400, 14px, 1.35): all UI text, buttons, tab labels.
- **Label** (500, 12px mono, 0.06em, uppercase): section heads like "COPIES" and "DEPLOY", and
  field labels above inputs. A name inside a label ("Type blog to confirm") drops the uppercase so a
  case-sensitive match can be read.
- **Data** (400, 13px mono, tabular figures): names, versions, digests, ids, ports, hosts,
  durations, timestamps, every number in a table. A name set inside a sentence is mono at 0.9em
  (`cv-inline-mono`). The log text alone is 12.5px mono, line height 1.6, to sit tighter than Data.
- **Metric** (500, 24px mono, tabular figures): the app page's name (`cv-apptitle`, 24px, line 1.15).
  No metric tile is built.
- **Wordmark** (600, 20px mono, -0.01em): the word "caravana", lowercase. The logo mark that sits beside it on some pages is under "Logo" in Components.

### Named Rules
**The Mono-Is-Real Rule.** If Nomad or the user's config produced it (`whoami`, `v24`, `node-1`,
`sha256:9f1c…`, `512 MB`, `14:02:11`), it's set in mono. If caravana is explaining something,
it's sans. Never mix the two inside one token.

**The Tabular Rule.** Every value that updates live uses tabular figures, so a number changing
in place never shifts its neighbors.

## Layout

- **Shell:** a fixed left sidebar (248px, Unlit Panel, a Hairline at its edge) with the brand block
  on top (the logo mark, the host and `caravana <version>`, a link to Home), a Workspace group
  (Home, Projects, Logs, Monitoring, Schedules), a Configure group (Domains), Settings in a block of
  its own and, at the foot, the account row: initials,
  "Account", the email in mono and a Sign out icon button. A sticky top bar (52px, Unlit Panel, a
  Hairline under it) holds the breadcrumbs on the left (`Default / production`: project and
  environment, never the app, whose name is the page's h1), then the live indicator, then "New app"
  at the right edge on every page. A skip link to the page sits above all of it.
- **Content:** a centered column, max 1440px, with 26px side gutters, 36px top and 60px bottom
  padding. It's a vertical stack, sections 28px apart. An app's page is tighter, as the design
  draws it: 26px top, 62px bottom, sections 23px apart.
- **Page header:** the headline and its lede, stacked, 900px wide at most. An app's header is
  different: a back-link row: one link in 13px mono fg-3, "← Shop / staging" (the project as the
  crumbs name it, then the environment; "← Default / production" at home), to the project's page on
  the app's environment; the same at every width, the project cut with "…" when the row would not fit
  on one line; then the name (24px mono), the status pill, the
  addresses and, at the right, the actions on one wrapping line, then the summary sentence, the
  "Other environments" line when the project has another, and the tabs. The actions are shown only
  when they can work: Restart and Stop… need a live version, and "Promote to <env>" needs a defined,
  running app whose newest deployment is healthy with its definition recorded; otherwise the
  environment's name is a plain link. The header's buttons and tabs have stable IDs, so the live
  swap keeps the focus.
- **Sections:** a mono label as the section's own heading over a panel. Rows inside panels are CSS
  grid with 1px dividers between them, 46-50px tall for list rows and 36px for table heads.
- **Apps page:** a main column plus a 400px right rail holding Activity (one deployment per row, the
  whole row a link to its app). What needs a human is said in the headline, not in a rail panel.
  Under 1452px the rail narrows to 360px, so it stays beside the main column on a 1440px laptop; it drops
  below the main column under 1412px, when the column beside even the narrow rail would be under 720px.
- **App pages:** seven tabs by intent, in this order: Running, Deployments, Configure, Logs, Requests, Backups,
  Security. The tab is named "Deployments", never "Ship". Running is the app's own page (the copies in a live
  table), Deployments holds the deploy form and the history, Configure is six sections (Overview, Source,
  Services, Variables & secrets, Domains, Integrations; see "Configure, Variables, Domains and Backups"),
  Logs the output of the copies, Requests the requests Traefik served, Backups the app's backed-up services,
  Security the image findings of the live version: it exists only while the image scanner is installed (no tab,
  and a 404 at its address, without it) and carries the findings tag's mark and count (see the
  Findings-Are-Debt Rule); the history's count line links to it. Each tab is its own URL. Every
  Configure section is its own URL too (`/apps/{id}/configure`, `.../configure/source`, `.../services`,
  `.../integrations`, and the older `/apps/{id}/variables` and `/apps/{id}/domains`): each draws the app
  header with the Configure tab current, the section nav, and no second back link. A static site app's
  Deployments tab uploads a file in place of the image fields, and its history names the site, not the image.
- **Login:** the only page without the shell. A centered 380px column on the bare ground: the mark, the
  wordmark, the host in mono, "Sign in", two 42px fields, one primary button, and the reset command in its
  own block under it.
- **Settings:** one page per entry under a sticky 232px nav of its own, inside the shell (see
  "Settings (feature 021)" under Components). Account is `/settings`; the others have their own addresses.
- **Primary actions:** the frame has two, as the design draws it: "New app" in the top bar, and on an
  app's page the header's "Deploy" (a link to the Deployments tab's deploy form, or "Start" for a
  stopped app). A page's own content adds at most one more, in the form it submits ("Deploy" on
  Deployments, "Save and deploy" on a Configure section), so pressing it deploys what that page holds. The
  header's Deploy never deploys by itself: a one-click redeploy from the header would be a surprise,
  and it would deploy without the edit in the form. An empty list doesn't repeat the top bar's New
  app. Everything else on a page is secondary, danger or ghost-weight.
- **Spacing rhythm:** 2 / 4 / 8 / 10 / 16 / 20 / 26 / 32 / 40 / 60px. Panel padding is 14-16px,
  gaps inside a grid 8-16px.
- **Narrow screens:**
  - Under 900px the sidebar goes. The top bar shows the mark and the wordmark (one link to Apps) and a "Menu" disclosure (a
    secondary small button) that opens a panel with the same brand, links and account row; the
    breadcrumbs hide and the gutters become 16px. Beside the 248px sidebar a 900px screen would
    leave only 600px for the page, so the switch is made before that.
  - A table stacks its rows by its own width, with a container query, not by the screen: the Apps
    table under 720px, the copies table under 660px. The column heads go; the name and the status
    stay on the first line, and each other fact keeps its column's name in small mono above its
    value (`data-label`).
  - Under 640px definition rows stack (label over value) and a deployment's time and trigger drop
    under its head. Under 480px the live indicator keeps its mark and hands its words to screen
    readers only.
  - On touch screens (`pointer: coarse`) every button and field is at least 44px tall, and so are
    the links that stand alone (an address, an app's name, the wordmark, the skip link, the sidebar
    links). A link inside a sentence keeps the line's height.
  - Tabs scroll sideways if they don't fit. The 006 pages' rules still hold: the login column stays
    380px at most, and a token row keeps its status pill and action in two fixed columns while its
    name and facts wrap.

### Named Rules
**The Problems-First Rule.** Every list sorts by status: failed, warning, rolling, healthy, idle.
What needs a human is always at the top.

## Elevation & Depth

Flat. Depth is distance from the panel face: four lightness steps (Unlit Panel, Panel Face, Raised
Control, Lit Control) and three border weights, never shadow. In dark the steps go up in lightness from
the page (the panel is a step lighter than the page, and controls step further up); in light they go
down (the panel is the brightest surface, and controls step down from it). Hovering a surface moves it
one more step away from the panel in both, and moves its border to Strong Edge. A toggle that is on (Pause, Wrap lines) is the one pressed
state: Lit Control ground, a brighter edge and a 2px Readout White bar inside its bottom edge. That
bar is a mark, like the underline of an active tab, not depth.

### Shadow Vocabulary
- **Overlay** (`--shadow-overlay`: `0 12px 32px` of the overlay shade, black at 45% in dark and
  oklch 0.30 0.02 255 at 16% in light, plus a 1px Control Edge rim): the Menu panel under 900px and the
  Revoke confirmation that opens under a token row. Nothing else.

### Named Rules
**The Overlays-Only Shadow Rule.** A shadow means "this is floating above the page". Panels,
cards, buttons and inputs never get one. Translucency and blur aren't used, except for the faint
warning tint inside an inline prerequisite.

## Shapes

Small, square-ish corners that read as machined, not soft: 2px for pills, 4px
for buttons, inputs, confirmations and command blocks, 6px for panels and the Menu panel. Nothing is fully rounded except the
healthy, rolling and idle status marks and the live indicator's disc and ring. Borders are always 1px hairlines.

## Components

Precise and unadorned: controls feel like labeled switches on a panel, not soft app buttons. A disclosure under a button opens in the page, not over it.

### Buttons
- **Shape:** gently squared (4px). Heights 28 / 36 / 44px (sm / md / lg), text 13 / 14 / 15px,
  weight 500.
- **Primary:** a Readout White fill with Unlit Panel text (in light, a Readout Ink fill with near-white
  text). At most one per view, for the page's main action.
- **Secondary (default):** Raised Control fill, Control Edge border, Readout White text. Hover
  moves to Lit Control with a Strong Edge border.
- **Ghost:** no fill, Body Text. Hover adds a Lit Control fill and Readout White text. For "Why?"
  and inline toolbar actions.
- **Disabled:** every button, whatever its kind, at opacity 0.45 with `cursor: not-allowed`
  (`.cv-btn:disabled`, one console-wide rule, feature 027.5). A disabled button says why beside it.
- **Danger:** Fault Ember text on its tinted ground with the Fault Ember edge. The border goes
  full Fault Ember on hover. Destructive actions confirm in a `<details>` disclosure under their button (see
  Confirmation), never in a modal.
- **States:** transitions are 120ms on `cubic-bezier(0.2, 0.7, 0.2, 1)`. Pressing nudges the
  button down 0.5px, with no scale. Focus is a 2px Signal Blue ring (`--color-focus`: at 55% in dark,
  full strength in light), offset 2px.
- **Shipped as:** `cv-btn` with `cv-btn-primary`, `-secondary`, `-danger`, and the sizes `cv-btn-sm`
  (28px) and `cv-btn-lg` (42px, the sign-in button). A link that does a button's job (Deploy, Show
  older, Deploy again) is an `<a>` with the same classes. A `<summary>` that opens a confirmation
  wears them too. Icons are Lucide, inline `<svg>` from the `icon` template function (`icons.go`),
  and only in buttons and the sidebar: plus (New app, 14px), rotate-ccw (Restart) and rocket
  (Deploy) before a label, house, folder and settings in the sidebar, log-out in the one icon-only
  button (Sign out, 30×30, with an `aria-label`). The app pages add lock (a secret's name), external-link
  (open a domain, 30×30, with an `aria-label`), file-text (Edit as .env), history (Restore), play (Back up
  now) and chevron-right and chevron-down (a `<details>` row's marker). There are no ghost buttons in the build.
- **Toggle:** a secondary button with `aria-pressed`; on, it shows the pressed state described
  under Elevation & Depth. Its label changes with the state only for Pause / Resume.
- **Labels:** a verb that names the outcome ("Revert to v22", "Raise to 2 GB"). An optional
  Lucide icon at 1.5px stroke may sit before the label (14px in a small button).

### Status pill and mark
- **Marks in the build:** ● healthy, ◐ rolling (a ring with its left half filled: a deploy copy
  starting, a rollout's progress line), ◆ warning, ■ failed, ○ idle. Also used bare, without a pill,
  before a sentence (a progress line, a warning, an error under a field).
- **Mark:** an 8px shape drawn in CSS, not a font glyph, so it never depends on which font loaded
  (`cv-mark-healthy`, `-rolling`, `-warning`, `-failed`, `-idle`). Healthy is a filled circle,
  rolling a circle with its left half filled (the one hard-stop gradient in the system), warning a
  rotated square, failed a square, idle an empty ring. Marks are `aria-hidden`; the word beside
  them carries the meaning for a screen reader.
- **Pill:** 22px tall, 2px corners, the status ground and edge, the status color as text, in Data
  mono at 12px, with the mark first (`cv-pill-healthy`, `-warning`, `-failed`, `-idle`; rolling is
  there too, `cv-pill-rolling`). An "idle" pill uses Raised Control and Label Text. The quiet variant
  (`cv-pill-quiet`) drops the tinted ground, edge and padding inside the Apps, copies and Activity
  tables; the mark and the word stay. The words are the status's own: healthy, failed, reverted,
  not running. A reverted deployment wears the failed look.
- **An app whose newest deployment failed or was reverted** is failed even while copies of an older
  version run: its pill reads "deploy failed" in the failed look, in the app's header and in the
  Apps list, where the row sorts first. With no healthy copy it stays "not running". The summary
  then leads with the one shared sentence, "v3 failed its health checks. v2 keeps running." (or
  "… No copies are running."), which the needs-you list says too. The Running tab's mark carries
  the pill's words as visually hidden text.

### Panels
- **Corner Style:** 6px.
- **Background:** Panel Face with a 1px Hairline border, overflow clipped.
- **Shadow Strategy:** none (see Elevation & Depth).
- **Rows:** a 1px Hairline divider between rows. A row turns Raised Control on hover.

### Inputs / Fields
- **Style:** Raised Control fill, Control Edge border, 4px corners, Readout White text, 12px side
  padding, **32px** tall (`cv-field`, the handoff's Input md). Values are sans 400 at 13px; a name, a
  path, a host or a number adds `cv-field-mono` (mono 400 at 12.5px). The sign-in page uses a 42px
  field on Panel Face (`cv-field-lg`, mono 14px). The label sits above in Label style, 7px over the
  field (`cv-fld`). A prefix or suffix (`GET`, `MB`, `s`) sits inside the field in Label Text, mono
  13px with 12px of padding on its side: the box is the field (`cv-field-box`) and its input is bare
  (`cv-field-input`), so focus and error draw around the whole.
- **Focus:** the border moves to Strong Edge and the 2px Signal Blue ring appears around it.
- **Hint / Error:** a hint below in 13px/1.4 Label Text (`cv-hint`). An error below in Fault Ember
  with the failed mark first, written as a sentence about what's wrong ("The new password must be at
  least 12 characters."). The field's border turns Fault Ember Edge (`aria-invalid="true"`), the
  error is announced (`role="alert"`), and the field is autofocused so the page lands on it.
- **Date:** the same field, its value in mono and centered in the box, in the page's color scheme.
- **Select:** the same ground and edge with a native menu in the page's color scheme (`cv-select`),
  **32px** tall like the field, 2px corners, mono 13px (the field's size), 11rem at least, label above.
  The browser's arrow is off (`appearance: none`); the console draws its own down chevron, 8×4 with 1.5px
  arms in Label Text (Body Text under the pointer and on focus, fg-4 when disabled: a mark, not text), its right end 12px in like the field's left
  inset, and 28px of right padding so a long value stops 8px before it. Two gradients draw it, so it takes a
  token and follows both themes (the CSP allows no `data:` image). It looks the same in Firefox, Chrome and Safari.
  It is the console's only select: the Apps filter's State and Kind, the Logs toolbar (Copy, Stream), the
  Variables page's Service, the Domains page's "Sends traffic to", Settings' Kind and Project. The
  buttons that sit in a row with selects (the filter's Apply and Clear, the Logs toolbar's) are 32px
  too, so the row is one height.
- **The .env editor:** a textarea on the darkest ground (Unlit Panel), Control Edge border, mono 13px
  on 24px lines, 300px tall at least (`cv-field-env`).
- **The Compose file editor:** the same mono textarea (`cv-field-file`), marked `data-indent="2"`: with
  `static/js/indent.js`, Tab indents with two spaces (each selected line with a selection), Shift+Tab
  takes them back, Enter keeps the line's indentation, and Esc then Tab leaves the field (no keyboard
  trap). The hint under it, "Tab indents with two spaces; press Esc, then Tab, to move on.", is drawn
  hidden and shown by the script, so without script the field and Tab are as the browser has them.
- **Checkbox:** `cv-check`, the accent on the box, the sentence in Readout White beside it.

### Notice
One line of status, in the voice of the screen: the mark first, then a plain sentence in Readout
White (`cv-notice`), balanced so no word is left alone on a line. A refusal is `role="alert"`; a
calm fact ("Your session ended. Sign in again.", "Password changed.") is `role="status"`. It never
has a solid fill and never a colored border. A live read that Nomad doesn't answer within the console's
limit says "Nomad didn't answer in time, so …" in the slot, mark and status of its "Nomad can't be reached
right now, so …" sibling. An action that Nomad doesn't answer within its limit says "Nomad didn't answer in
time, so …" in the slot, mark and status of its "Nomad couldn't …" sibling, without the raw error. When Nomad
may have taken the call, it says what may have changed and names the action that finishes it ("Delete it again
to finish."), never "nothing was …". When Nomad answered with an error, the sentence is "Nomad answered with an
error, so …: <cause>", without "Try again in a moment"; a "Nomad couldn't …" sentence that is true for both causes
stays. "Nothing was …" is said only when Nomad can't have taken the call: a read, a failed dial, or a call that
Nomad refused before it did anything. A page that only asks says what caravana can't tell, never what wasn't done.
A place that couldn't be reached is named, and never blamed on Nomad.

### Command block
A command someone has to copy gets its own block (`cv-cmd`): Raised Control fill, Control Edge
border, 4px corners, Data mono 13px, selected whole with one click, wrapping only when it must. It
is never run into a sentence, where it would break across lines. A quiet variant (`cv-cmd-quiet`)
drops the fill and uses Label Text for secondary examples such as a `curl` line.

### Token row
The API tokens page's table (see Settings, feature 021): a grid row inside a Panel with a 9px mark, the name in
Data mono with "made …" under it, what the token can do, when it was last used and its expiry ("expires in
80 days", "never expires", "expired …", "revoked …"), then the action. Times are relative, with the exact
time in the `title`. Only an active row has "Revoke", which opens a confirmation under the row.

### Logo
The mark is four travellers on one path: a disc, a quarter-disc, a diamond and a square, stepping down
and to the right. It has one ink and no color of its own: it is `currentColor`, set to Readout White
(fg-1) in the console by `.cv-logo-mark`, and it is never a status color. The brand files are in
`internal/ui/static/brand/` (`mark.svg`, `lockup.svg`, `favicon.svg`, `favicon.ico`, `apple-touch-icon.png`).
- **Construction:** the golden ratio φ. A piece is S across, the gaps are S/φ³, and the mark is S·φ² tall.
  `TestBrandMarkMatchesTheFiles` keeps the inline shapes in step with the files.
- **Size:** at least 16px tall (the height of the pieces). Below 24px it uses the favicon's geometry, which is
  hinted to whole pixels; from 24px up, the mark's own. Clear space on every side is one piece, 1/φ² (about
  0.38) times the mark's height: 12px around the 32px mark (the sign-in column's 14px gap), 8px around the
  20px one.
- **Drawn inline, never as `<img>`:** an SVG inside an `<img>` doesn't inherit `color`, so the mark would
  stop following the theme. `brandMark(height)` (`brand.go`) writes the `<svg>` with `fill="currentColor"`,
  `aria-hidden="true"` and no `style` attribute (the CSP forbids one); the wordmark beside it is its
  accessible name.
- **Where it appears:**
  - the sign-in page and plain message pages: 32px, above the wordmark, at the column's left edge, 14px apart;
  - the narrow top bar (under 900px): 20px, 8px before the wordmark, both in one link to Apps;
  - the sidebar's brand block: 24px, centered in a 26px slot, 10px before the host's name, with no tile
    behind it (the maintainer, 2026-11-17: the logo instead of the server's initial; the host's name
    beside it still names the server);
  - the tab icon (`static/brand/favicon.svg`, with `favicon.ico` and the apple-touch icon): the one brand
    file with fixed colors, a light mark on a `#0d0e11` tile so it reads on any tab bar;
  - the README: fixed-color lockups in `docs/brand/` (a dark-ink one and a light-ink one, picked by the
    reader's theme).
- **Where it doesn't:** anywhere at status-mark size, by the rule below.

**The Keep-the-Mark-Away-from-Status-Marks Rule.** The mark's pieces are the status shapes: a disc, a
diamond, a square. It never appears at status-mark sizes (7 to 10px) or inside a list row, where one of its
pieces could be read as healthy, a warning or a failure. Its minimum is 16px.

Don't give it a status color, a gradient or a shadow; don't rotate or re-order the pieces or swap one for
another shape; don't set the wordmark in another typeface (IBM Plex Mono 600).

### Navigation
- **Sidebar:** only pages that exist are linked, in the handoff's order (feature 027.5): Home, Projects,
  Logs, Monitoring and Schedules under a "Workspace" Label, Domains under a "Configure" Label, and Settings
  below. Each item is 34px tall with 4px corners, a 16px Lucide icon in Label Text and the
  name in Body. The current one sits on Raised Control with its text and icon in Readout White and a
  2px bar inside its left edge in Signal Blue (a bar, not a fill: the accent is kept for this and
  focus). Home is current on the Apps list, Projects on the Projects pages and on every page of an
  app, Settings on Settings. The brand block above links to Home (the 24px logo mark, the host in
  14px sans, `caravana <version>` in mono); the account row below shows
  initials in a 30px disc, "Account", the email in mono (cut with an ellipsis) and a Sign out
  icon button, which stays a POST form.
- **Menu (under 900px):** a `<details>` whose summary is a small secondary button, opening a panel
  of the same blocks on Panel Face with 6px corners and the overlay shadow, 360px at most.
- **Tabs:** five, by intent (Running, Deployments, Configure, Logs, Backups). They are links to their own pages, 46px tall, 26px apart, sans 500 at
  13.5px, over a Hairline rule. Inactive tabs use Label Text, turn Body Text on hover, and the
  current one (`aria-current="page"`) is Readout White with a 2px Readout White underline. A mono
  count may follow a label: Running carries its copies, Deployments the live version. Running
  also carries a 6px status mark before its label (rolling ◐ or warning ◆) while the app isn't
  healthy, and none when it is.
- **Breadcrumbs:** in the top bar, every segment a 30px mono 500 link (Body Text, Raised Control
  ground on hover), separated by a "/" in 16px mono, the last one current in Readout White and cut
  with an ellipsis if long. An app's pages read `project / environment`; its tabs add no segment.
  A back arrow (← in 13px mono fg-3) leads one level up, to the crumb before the page, and names where
  it lands: "← Shop / staging" on an app, "← Servers" on a server, "← All templates" on a template. It
  never leads to Home unless Home is that level, and never to where the person came from.

### Live indicator
The top bar's readout of the page's event stream (`cv-live`). It is hidden until the script knows
the stream's state, and each state has its own shape and words, so none depends on color:
- **Live:** the 6px healthy disc and the word "live". The disc pings once when the stream opens.
- **Reconnecting:** the tilted warning square and "Reconnecting…". The browser retries by itself.
- **Signed out:** the idle ring and "Signed out. Sign in again.", the second sentence a link back to
  the page the admin was on. A page rarely stays to show it: see *When the sign-in ends*.
It sits in Data mono at 12px in Label Text; under 480px only the mark shows, with the words kept for
screen readers. It is a polite `role="status"`.

### When the sign-in ends
A page whose sign-in ends (the stream's `ended`, or a part or an htmx form answered 401 with
`HX-Redirect`) doesn't stay with its data on it. With nothing typed on it, it goes to the sign-in page
at once, which comes back to it; the move replaces the page in the history, so Back doesn't return to
the data. With something typed in a form that sends (a GET filter is not a draft), it stays, so the
draft isn't lost: the warning panel of a stale form (`cv-panel cv-stale`) opens `<main>` with "Your
sign-in ended." and "What you typed is still here. Sign in in a new tab, then come back and send the
form again.", then "Sign in in a new tab" (primary, its sign-in lands on `/signed-in`,
which says to close that tab and send the form in the first) and "Discard and sign in here" (secondary,
it says the draft goes; its sign-in comes back to the page). The panel is
in every shell page's HTML, hidden, and gets its `role="alert"` and the new tab only when shown; everything
else in `<main>` is hidden and inert but the forms with something typed in them. The draft lives only
in the page, never in storage.

### Empty state
A list with nothing in it (`cv-empty`) says what is missing in a 15px sentence, one line in Label
Text on what to do, and the one primary button that does it. It never shows a column of "none".

### Table and rows
The Apps table, the copies table and the history are grid rows inside a panel with 1px dividers and
a Raised Control head of 36px in Label style (the history has no head). Names, versions, times and
counts are Data mono. A cell of several lines (images, addresses) puts each on its own line, cut with
an ellipsis and with the full value in the `title`. A copy that restarted shows its count in Caution
Amber; the number is there either way. Stacking is described under Layout.

### Deployment entry (history)
One entry per deployment, newest first, in a panel row. The head line: the version in mono, the
status pill, then at the right the trigger, time and duration in muted mono. Under it, in order:
- one sentence in Readout White, 14px, with names and versions in mono ("v8 failed its health
  checks. Nomad rolled back to v7, which is serving.");
- the rollout's progress with the rolling mark, while it runs;
- the raw Nomad error in muted mono, set apart;
- at most one action button (a secondary small button);
- deploy warnings, each with the warning mark, the field in mono, then what changed in meaning;
- the images as deployed, pinned digests in muted mono, the full value in the `title`.
A "Show older" secondary button ends the list when there is more.

### Failed-deploy treatment
A deploy that didn't hold is said once, in a sentence, and fixed with one action, never in an alert
box. Wherever it appears it is the same:
- the Apps headline names the app first: "1 app needs you: whoami has a failed deploy." An app with
  healthy copies and a failed newest deploy still counts. So does a reverted one, as the needs-you list
  holds it (what runs is what was running, but it is a deploy that didn't hold); its pill reads
  "reverted" in the failed look;
- the app's list row and its page header carry the failed pill, and the row sorts above healthy
  ones (The Problems-First Rule);
- on Running, an app with no copies says "No copies are running." and, under it, "v8 failed: see
  Deployments." with the link;
- on Deployments the entry carries the sentence, the raw error and the one action on the newest
  entry only: "Deploy again", or "Change the image" when the image wasn't found. The action links to
  the deploy form above it.

### Run a command (feature 020.5, and 040's schedules in a copy)
The result of a command says only what Caravana knows. Its pill has four outcomes: **finished** (healthy
for exit 0, warning for another code), **failed**, **not started** and **unknown** (warning). Nomad can
answer a command before it started, with exit 0 and no output; Caravana never takes that for a result.
- **A real exit code stays the outcome.** When the command was followed to it, the page says "It finished
  with exit code `N`. What it printed was lost: Nomad answered before the command started."
- **Unknown** is a command that never marked its start after Nomad answered early (about 15 s): a warning pill,
  "unknown", and "Its result couldn't be confirmed: ... so it may not have run yet or may still start." with what to
  check. Caravana never runs the command again. The recent actions row is quiet: warning, "unknown", with the reason
  in sans; there is no exit chip. A schedule run in that state is a failed run. Live activity draws it as a warning:
  "Couldn't confirm that `php` ran in whoami from the console.", never "didn't finish".
- **Never ran** is an unknown command that Caravana stopped and proved had not started: the failed pill "not
  started", "It never ran: Nomad didn't deliver it to its copy within 15 s, and Caravana made sure it won't start
  later. You can run it again.", no output blocks. Its recent actions row is failed "not started" with the cause in
  sans; Live activity "`php` never ran in whoami from the console."; a schedule run in that state is `could_not_start`,
  a failed run. A held command at the limit says the same, never "stopped at the limit".
- **No shell, exit 0, nothing printed** is a success with a note: "finished", a healthy "exit 0", and "Its result
  couldn't be confirmed: the image has no shell to check with." in sans. No Output or Errors blocks, no warning, no
  needs-you item, no notification, and Live activity unchanged.
- **A lost or uncaptured output, and a result from an image with no shell, leave out the Output and Errors blocks**
  and the "This output is shown once; it isn't kept." footer: there is nothing to show once, and "Nothing." would
  say the command printed nothing.
- **"Stopped" only when Caravana proved it.** A command still running at its limit is stopped by Caravana, and
  called stopped only when no process of it is left: "It didn't finish in time, so it was stopped." and a schedule's
  "Stopped at the 5 min limit.". When that can't be proven, it "didn't finish in time and may still be running:
  Caravana couldn't confirm that it stopped", with what to check. A schedule run in that state is a failed run, and
  its recent actions row reads "Timed out after … and may still be running." in sans. A lost output adds its own
  clause and never explains why the command couldn't be stopped. A command Caravana ends before its limit (a Stop,
  the app's stop, a schedule's removal, Caravana stopping, a closed request) is stopped the same way, with the same
  two outcomes. A run stopped by you whose command can't be confirmed stopped is a failed run.
- **A schedule run whose command never marked its start is a failed run**, not a warning: nobody is watching, so it
  reaches the owner as the failed runs do, with no exit code in its title ("Its result couldn't be confirmed: ..." in
  the needs-you line). A run whose command had no shell to check with is an ok run with the note ("Finished in 2 s.
  Its result couldn't be confirmed: the image has no shell to check with."). A run in several copies names the first
  copy with the problem.

### Log view
The Logs tab: a toolbar, then a panel of mono lines. (Feature 024 replaces this with the Logs page below; the
`.cv-log*` rules stay until its template lands.)
- **Toolbar:** two labeled selects (Copy, Stream) and an Apply secondary button, a plain GET form
  that works without script. At the right, two toggles that exist only with script: Pause and Wrap
  lines.
- **A line:** a 3-column grid of Data-like mono at 12.5px: the copy's short id (8 characters, Label
  Text, full id in the `title`), the stream tag, and the text in Readout White. A stderr line carries
  the word "stderr" in its tag column; a stdout line leaves that column empty. The tag is a word in
  the line's own column, not a color. A line is always set as text, never markup.
- **Text:** keeps its spaces and doesn't wrap, so the list scrolls sideways; Wrap lines lets it
  wrap. The list is 70vh tall at most and scrolls; it follows new lines only while the reader is
  within 24px of the bottom.
- **Pause:** the button becomes "Resume" and a note at the top of the panel counts what arrived:
  "Paused. 12 new lines." The lines are held and drawn on Resume.
- **Cap:** the list keeps the newest 5,000 lines; when older ones go, a note says "Older lines were
  dropped."
- **Empty:** "No output yet. New lines appear here."

### Confirmation
A consequence is confirmed in the page, under its button, with a `<details>` disclosure (`cv-confirm`),
so it works without script. The summary is the button; the body opens below it on Raised Control:
- the body is 520px at most, 4px corners, a Control Edge border, 14px 16px padding, a plain sentence in
  Readout White about what happens, then one button;
- **Replace token** and **Revoke token** say that the current token stops working at once. Revoke's
  confirming button is danger; so is Revoke in a token row, where the body opens as an overlay under
  the row's right edge so the three columns keep their widths;
- **Delete app** sits last on Configure's Overview, in a wide panel of its own like the others (no colored
  edge: colour is status only), as a danger small button. Its body says what goes with the app, asks for the
  name ("Type blog to confirm"), and its "Delete blog" button is disabled until the field holds exactly that
  name, case and all. The server checks the name again. After a refusal the disclosure opens by itself with
  the error under the field.

### Configure, Variables, Domains and Backups (feature 021)
The handoff's app pages, with what the console can do today. Every change on them is a deploy, so each
submit says so ("Save and deploy", "Set and deploy", "Remove and deploy", "Add domain and deploy"); there is
no pending state and no Discard. A stopped app's forms say "The app is stopped: start it first." where the
submit would be, and an app edited through its Compose file shows its tables read-only with "This app is
edited through its Compose file." (secrets can still be set and removed). A secret's value is never
drawn, not its length either: ten dots and a lock icon.
- **Configure** (feature 059, from the maintainer's mockup): six sections, **one concern per page, one deploy
  per change**; each is its own address with its own form and submit on the page's revision. Under the tab
  row, `.cv-cfg` is a wrapping flex row (gap 28px): the **section nav**, then the body (a column, gap 16px).
  The nav is Settings' nav (`cv-snav-item`, `cv-snav-text`, `cv-snav-count`) with the `cv-snav-inpage`
  modifier (not full height, no right border, sticky, 2px gap): Overview, Source, Services, Variables &
  secrets, Domains, Integrations, no title, group labels or icons, a mono count on Services, Variables &
  secrets and Domains, and the current one `aria-current="page"`. Under 900px it is Settings' strip, a row
  that scrolls sideways. Each body opens with a Label head and one 13px `cv-note` sentence; a section's
  notices (stopped, copied, a refusal) sit above them.
  - **Overview** is read-only: a grid of `cv-panel`s (`repeat(auto-fit, minmax(320px, 1fr))`, 18px padding,
    gap 12 inside, 16 between) in this order, each a Label head, lines and a foot of small secondary
    buttons: Source (what the app is made from, one strong line), Variables & secrets, Services (wide: a
    mono row per service in four columns, stacking under 720px), Domains, Backups, Schedules, Integrations
    and, last and wide, Delete app. An app with no definition draws Source, Integrations and Delete only.
  - **Source** holds how the app is made. An image app has a `cv-panel` per service with Image, Container
    port and "Domains go to" (a select of the service's ports when it has several ports and domains: saving
    sets the port of every one of its domains and nothing else of them), "Save and deploy <service>" and
    beside it "<other> is left as it is."; a kept-file app has only the Compose file, Preview, "Against the
    app today" and Deploy, with "Secrets, domains, health checks and backups stay as they are."; a built app
    has the Build panel and Git access; an app with no definition has the Define form. A service whose image
    can't be pulled for want of credentials gets the dashed "Needs a container registry" notice. "Deploy from
    Compose" is a panel under the image forms.
  - **Services** has one `cv-panel` per service: its name in mono and, muted, its image and volume, then
    groups in a grid (`repeat(auto-fit, minmax(300px, 1fr))`, gap 18 and 28): Copies & size (Copies, CPU in
    MHz, Memory in MB, Ceiling in MB, in four columns), Health check (a `GET` path, Every in s and Timeout in
    s, and one sentence that new copies must pass it or the deploy is reverted), then Placement and Scaling as
    their own forms, and read-only Identities, "Also set" (entrypoint, command, arguments, volumes) and
    Backups ("Changed on the Backups tab"). "Also set" and the app's read-only panels draw DNS and Published
    ports beside three more rows for apps like OpenSearch: Limits ("nofile 65536" and "memlock unlimited" when soft and hard are the same, "nofile 32768 (soft) · 65536 (hard)"
    when they differ), Kernel settings ("net.core.somaxconn = 1024", mono) and
    Files (the path in mono, then "mode 0400", then the size or "from secret `NAME`", words in the text face). The foot (a 1px rule, 14px above) holds "Save and deploy
    <service>" ("Save and deploy" for one) and the muted "<others> is left as it is." For a kept-file app
    Copies & size has Copies, Memory and Ceiling as inputs written into the file, CPU as text and the muted
    "Saving writes copies and memory into the Compose file and keeps its comments and layout. CPU is changed on Source."; a file whose values can't be rewritten
    safely (an alias, an anchor) keeps the text with "Set in the Compose file." and the reason. Below the
    service panels, a Container security `cv-panel` (`cv-label` title, feature 067): the state in fg-1
    ("Hardened: …" or "Docker's defaults: hardening is off for this app."; while the last deployment ran with
    the other setting, "Hardening is on/off from the next deploy: the services still run with …", so the
    panel never calls running copies hardened before they are), a text-sm fg-3 note, and for
    maintainers a `cv-confirm` whose secondary summary and primary submit both read "Turn off hardening" or
    "Turn on hardening"; it deploys nothing, and its confirmation says the next deploy replaces every service.
    After a change the saved line says only "Saved. Nothing changes until the next deploy, which replaces
    every service.", with the healthy mark when hardening was turned on and the idle mark when it was turned off
    or nothing changed (turning protection off is never shown in green).
    After Scaling, each service has a read-only Container security group: one fg-1 line when it asks for nothing ("The
    default: …" or "Docker's defaults."), otherwise `cv-also` rows (Capabilities, New privileges, Process
    limit, Root filesystem; each value is one inline span, so a list wraps as text), the "Asks for more than
    the default: …" note in the deploy warning's words (capability names mono), and "Set through the Compose file, the overlay or the
    API." Neither
    of the handoff's switches (auto-revert, canary) is drawn: they are not choices here.
  - **Variables & secrets** and **Domains** are their own pages (below), drawn in the same frame.
  - **Integrations** has three panels: Webhook (with its call as a `cv-cmd` block once a token exists),
    Deploy token and Export. A token is shown once, in the answer that makes it. Under the Deploy token button,
    a `cv-note` points people who maintain the project to its settings' Deploy token section ("A token for every app
    of project shop is made in its project settings.").
  - **Backups tab, Change the policy…:** each backed-up service's `<details>` offers a confirmation form like
    "Back up daily" with Engine, Schedule and Keep, and "Save and deploy"; the restore schedule, destination
    and copies keep their own forms.
- **Page head** (Variables, Domains, Backups): the title in sans 500 at 18px (the app header owns the h1),
  one sentence in Body, the page's actions at the right, secondary small buttons and one primary
  (`cv-pghead`).
- **Tables** (Variables, Domains): a `cv-panel` of grid rows, a 38px Raised Control head in Label style,
  rows 52px at least with 1px dividers, Raised Control on hover. A Variables confirmation opens as an overlay
  under its row's button, so the panel doesn't clip; a Domains row's (feature 023) opens inline, in the open
  row's detail (see Domains). A narrow table stacks its cells by its own width. On a kept Compose file's
  app, a plain variable's row has "change in the file" where a secret's has Remove: a quiet link to Source
  (`cv-vact-link`, sans 12px, fg-3, underlined in line-3), not a button, so many rows don't make many buttons.
- **Backups:** a banner when there is no destination (Panel shape, warning mark, one button), a row for
  each service that could be backed up and isn't (warning mark, a sentence, "Back up daily"), then one
  `<details>` per backed-up service: the summary row (chevron, status mark, what, how often and kept, last
  backup, size), and under it the restore-points strip (30 days, a bar for a healthy run linking to its
  row, a gap for none), the host path and size of a volume, the last ten runs with "Restore…", and the
  buttons. Restores come after. "Back up daily" is a confirmation that says what it will do; a failed run's row
  leads with a plain cause (from a fixed table) before the mono detail; the strip's bar is restorable when
  the day has any healthy run, with a failed cap when its newest run failed. A summary row is read to a
  screen reader as "<service>, last backup failed" before its visible text. Feature 036 adds, with no new
  class: "Pin…" and "Unpin" on a run (a pinned run says `pinned <label>` in its meta line and is always
  listed, past "Show older"; "Keep" reads "7 backups, plus 1 pinned"), under the strip a line "Restores
  <label> every day at 04:00 UTC · last: …" with a `cv-note` while no backup carries the label, and
  "Restore on a schedule…", a confirmation form like "Back up daily" with "Stop restoring" beside Save. A
  restore says who started it ("by you", "on schedule from <label>") and a skipped one has the idle mark.
- **Variables:** "Keep as a secret" is ticked when the form is drawn, because most values are secrets; the
  form sends a hidden `secretChoice` so an unticked box (which sends nothing) differs from a post that
  isn't this form, which is read as a secret.

### Settings (feature 021)
One page per entry, as the handoff draws Settings, with what the console has today. A grid of a 232px nav
and the content, in the shell's frame; the shell's own page padding is off for these pages (`cv-page-settings`).
- **Nav:** `<nav aria-label="Settings">`, sticky under the top bar (`top: 52px`, the rest of the window
  tall, scrolling by itself), a Hairline at its right. The word "Settings" at 18px, then the groups: Account
  alone, **Connections** (Registries, Backup storage, Certificates, Notifications), **Security** (Sign-in, then API
  tokens) and, last, **This browser** (Appearance: the theme, Match the system, Light or Dark, kept in a cookie of
  this browser and not in the installation, which is why the group says so). A group
  with no entries isn't drawn, and no entry is drawn for a feature that doesn't exist yet. An entry is a link
  32px tall with a 15px icon, its label, and at the right a count or a mark. The current one has the Raised
  Control ground and no left bar (the bar is the sidebar's). Under 900px the shell's own narrow rule applies
  (no sidebar, the Menu bar) and the nav is a row of links above the content, scrolling sideways, with the
  current entry first (CSS `order` on the same links, the groups dissolved with `display: contents`) and a
  fade at the right edge (`mask-image`); it is
  positioned so its screen-reader-only spans stay inside the scroller, and `.cv-page-settings` drops the
  shell's narrow padding after the layer, which would otherwise win. The sidebar's Settings stays current on every Settings page, and the crumbs
  read "Settings / <entry>".
- **The count-or-mark rule.** Each entry has one function (`registriesState`, `backupStorageState`,
  `certificatesState`, `notificationsState`, `tokensState`) that gives its count, its nav mark, and the mark of each of its rows; the
  nav and the page's rows both read it. The nav marks only what is breaking, and a mark wins over the count;
  the rows mark more: a state the owner chose (a paused channel) or one that is chronic (a full token that
  never expires) marks its row and has its note there, and leaves the nav showing the count. Registries: ■
  when a registry's last test was refused (○ never tested, or changed since: a save that changes the
  credentials forgets the last test; ● passed), else how many. Backup storage has no count: ■ in the nav and
  on the row when the last backup failed, ◆ when no destination is set while a service has a backup policy.
  Certificates (feature 023): ◆ when any certificate is expiring, else how many are issued (Traefik's own and
  pending ones aren't counted); a row is ● issued, ◐ pending, ◆ expiring, ○ Traefik's own or a failed
  handshake. Notifications: ◆ when a channel's last delivery failed, else how many (paused ones included; a paused
  channel's row is ◆). API tokens: ◆ when an active token went unused for more than 90 days (a token never used
  counts from when it was made, so a fresh one is never flagged), else how many are active; a full token with
  no end date is ◆ on its row only; an expired or revoked token is ○. The nav's spoken reason puts a failure
  first and names both when both hold.
- **Content:** 1180px at most, padding 36px 32px 64px, 22px between blocks. The head is the headline
  (30px, 400) over a 15px sentence, and the page's one primary action at the right (small, with a plus).
- **Secrets in a form** (the Compose form of New app, the only one that has them: the Compose form of an app
  that exists holds only the file) are
  rows: the name at the left (mono, wrapping inside its column), the password input at the right, the
  "Leave a value empty to keep it." hint said once above; the add rows are a name input and a value input side by
  side under heads drawn once. Never a column grid of names: a long one (`Auth__Providers__X__ClientSecret`)
  would run into the next. Under 640px a row stacks and the add rows' labels show in place of the heads.
- **Setting rows** (Account, the add and edit forms): a panel of rows, a 220px label with its 13px hint at
  the left and the controls at the right, 24px between, 18px 20px of padding, a Hairline between rows. Fields
  are the 32px field at 360px. The form's primary button ends its last row.
- **Connection rows** (Registries, Backup storage, Notifications): a 9px mark, the name in mono over its kind,
  the state in two lines of mono, "used by N", and the actions as small buttons (a channel's kind line also
  says in words what it sends when that isn't everything: "Webhook · problems only") (Update password is the one
  primary, only on a refused registry). A row that needs the owner has its note under it, indented past the
  mark. Edit, Remove, New signing secret and Revoke are `<details>` confirmations that open over the rows
  below, so these panels don't clip; a row's confirmations close each other. The backup destination's row is
  itself the summary of the details that opens its form. A narrow panel stacks a row's cells.
- **Add panels** (Registries, Notifications, API tokens) open with a Label row naming what they add, so `#add`
  and `#new` land on a named thing.
- **Token table:** a 38px head (Expiry column 170px), then rows of mark, name over "made …", what it can do, last used, expiry, and
  Revoke; sorted active (problems first), expired, revoked, the last five expired or revoked and then a "Show
  older" link (`?older=1`). "never expires" is in the warning hue for a full
  token.
- **New token form:** a Can do row (`cv-radios`: "Everything you can do", "Deploy only") and, for a deploy token,
  a Deploy to row (`cv-tk-deploy`, hidden by `#new:has(input[value=all]:checked)` like the Notifications kinds)
  that holds one select grouped by project: an `<optgroup>` per project, "Shop · Every environment" first, then each
  environment that isn't a preview ("Shop · staging": every option's label names its project, since a closed select shows
  only the label), then App name (optional). A grouped select is used only where one choice is a
  pair (project, environment); its closed state shows only the option's label. A project's settings has a Deploy token
  section that reuses the Name and Expires fields' words, hints and refusals.
- **Certificates** (feature 023, `/settings/certificates`; values in `specs/023-domains/contracts/domains-screen.md`):
  the head "Certificates" over "HTTPS certificates for every domain come from Let's Encrypt and renew 30 days
  before they expire." (without Let's Encrypt: "This caravana was installed without Let's Encrypt: Traefik serves
  its own certificate."; on the staging issuer: "Certificates come from Let's Encrypt's staging issuer: browsers don't
  trust them. Run the installer with the real issuer when the domains are ready."), no action. The Domains page's banners stand above for each expiring certificate
  (same markup, Check again). Then a Label "Domain certificates · 12 certificates" (it counts issued and expiring certificates only, as the nav
  does; Traefik's own and pending ones are rows but not certificates: with none the Label says "· 8 domains · none issued yet",
  or "· 8 domains · no certificates: installed without Let's Encrypt" when the issuer is none) over a panel: a 34px ink-2
  head and rows of 46px, columns `14px minmax(0, 1.4fr) minmax(0, 1fr) 150px minmax(0, 1.1fr)`, gap 18: the 9px
  mark, the domain (13px mono, a link to its row on `/domains`), the app (mono fg-2), the issuer ("Let's
  Encrypt", "Traefik's own", fg-3), the expiry (12px mono: "renews in 61 d" fg-3, "expires in 6 d" in the warn hue,
  "waiting for Let's Encrypt", "—"); problems first. Under 640px a row folds to label and value. Then the Label "How
  certificates are issued" with **Edit** at its right, a `<details>` whose form opens inline under the button
  and pushes the panel down (the heading and the `<details>` share the head's one grid cell, so the summary
  stays on the heading's line; no overlay), holding Warn when alone (a select of 7, 14 and 30 days, Save), over a panel of three rows (`220px 260px
  minmax(0, 1fr)`, gap 24, padding 14 20): **Issuer** ("Let's Encrypt", "none") and **Contact email**, both
  read-only because they are Traefik's static configuration ("Set when caravana was installed; run the
  installer again to change it."), and **Warn when** ("14 d before expiry", "Sends to the channels set up in
  Notifications."). Without Let's Encrypt (`acme=none`) Warn when is drawn disabled: the Edit form's select
  (fg-3) and Save (faded) are disabled, so it posts nothing, with "Applies once certificates are issued." under
  the select and before the row's note; the API still takes the setting. A saved window answers 303 with a notice; the checks already stored are judged again at once.
  Nothing here pushes the page wider: every track, fixed ones included, is `minmax(0, …)` (so the 220/260px columns and
  the table's 150px one shrink first), the hint column wraps (`overflow-wrap: anywhere`), and the section head's children
  have `min-width: 0` so Edit always stays inside.
- **Sign-in** (feature 033, `/settings/sign-in`, icon `fingerprint`; `specs/033-passkeys/contracts/console.md`): no count or
  mark in the nav. The head is "Sign-in" over "How you sign in to this caravana: passkeys and your password.". Three
  blocks, each a Label over a panel of setting rows, no new pieces: **Passkeys** (a row per passkey: the name over its domain
  in mono; "Added Oct 22 · Last used 3 hours ago" or "Never used", "· Synced"; a passkey made for another domain has a warning
  notice, "Made for `old.example.com`: it doesn't work at this address."; Rename and Remove are `<details>`; the last passkey of
  a domain while password sign-in is off has no Remove and says why), **Add a passkey** (one sentence about where passkeys work
  when they can't here; "Confirm it's you first" with the password form and "Use a passkey" when the session hasn't confirmed in
  10 minutes; else the Name field and the one primary button), and **Password sign-in** ("On" or "Off (passkeys only)", one
  secondary button; "Turn password sign-in off" is disabled with its reason when no passkey exists for the console's domain). The
  buttons that need script, and the block that holds them, are drawn `hidden` and shown by `passkeys.js` only where the browser
  can use passkeys. On `/login` the passkey button is secondary under the password form, primary when the form is hidden because
  password sign-in is off. Nothing the browser posts for a ceremony is drawn back.
- **Shown once** (a new token, a new signing secret): a panel drawn first, in the response of the post that
  made it: the sentence, the value in a box that selects whole, and for a token its `curl` example. It is in
  no address and no later page; the Copy button stays hidden without script.

### The Apps home and the deployment's stages (feature 021, page 4)
Values from `contracts/page4-home-deploys.md`. The home's main column reads: headline, needs-you,
Deploying now, the filter, the groups.
- **Deploying now.** A Label, then one panel per app with a rollout in progress, newest first, padding 20,
  gap 16, the border in Rolling Line. Head row (gap 14, wraps): the app's name in mono 500 18px, its
  `project / environment` in muted mono 13px (left out in Default / production, like the rail's), the
  rolling pill ("v24 rolling out"), a spacer, "View deployment" (secondary small). No Roll back: Nomad
  reverts a failed rollout itself. Facts grid (`auto 1fr`, gap 10/20, aligned to the start, every row's
  first line 26px so a label sits level with the first chip): **Change** (what the deploy carries:
  "Pushed to `main` by ana · `4e0a77a`", "Promoted from `staging`", "`v3` deployed again", "Deployed from
  the console", "Deployed through the API by `ci-github`", "Deployed by the webhook") and **Copies**: the
  chips, and under them, always on a line of its own, "1 of 2 new copies healthy". A chip is 26px tall,
  ink-2 ground, 1px line-2 edge, radius 2, mono 12px: a 6px mark, the app's name (the service's, with
  several), the version the copy runs (`v6`, a step brighter than the ID) and the copy's short ID
  (`slow v6 89038f01`). The new version's copies come first, then the ones still serving the old
  version, then the ones Nomad is stopping. A starting copy has a dashed Rolling Line edge and the half
  mark; a stopping one ("draining": only a copy told to stop, never an old copy that still serves) a
  dashed edge, the idle ring and struck-through quiet text. Each chip says its role to a screen reader:
  "new, healthy", "new, starting", "serving, v5", "draining, v5". No chips: "Waiting for Nomad to place
  the first copy." The region is its own live region on the deployments and copies notices and is empty
  (hidden when nothing rolls out).
- **The filter.** A GET form between the needs-you list and the groups: a search (32px mono, 280 wide),
  a state select (All states, Needs you, Rolling out, Healthy, Stopped, Not deployed), a kind select (All
  kinds, Image, Compose, Database, Volume), Apply, and Clear when any is set; the whole row is 32px.
  "Needs you" is the apps with an item in the needs-you list above (a failed or reverted deploy, a failed
  backup or restore, a crash loop, unhealthy copies, ...); a stopped app is only Stopped. Drawn only with more than
  5 apps, and ignored under that. It matches name, project, environment, images and domains in any case.
  The groups hold only what matches, an empty group isn't drawn, and nothing matching is "No app matches."
  with Clear. The headline and the needs-you list are about the whole caravana and never filtered. The form
  sits outside the reload's way (`hx-preserve`), so a refresh never takes away what is being typed, and
  the region's refresh address carries the query.
- **The name never breaks mid-word** (review of 025, with the Platform panel beside the table at 1600px, where the
  name column is its 96px floor). `.cv-namecell` wraps (`flex-wrap`, gap 2 10): the name is one line
  (`white-space: nowrap`, `min-width: 0`, an ellipsis when it alone is wider than its cell; the cell's `title`
  has the whole name) and the kind word (`flex: none`) drops under it when the two don't fit side by side.
  At 1600px the table is about 870px wide (name 96), at 1440 the 360px rail is beside a table of about 748px
  (name 96), at 1100 the rail is below the table (name 96); under 720px of its own width the row folds and the name has the whole line, so nothing scrolls sideways
  at 390. On touch screens the name's 44px target is padding, so the ellipsis still works.
- **The kind word.** After an app's name in the table, mono 12px muted, gap 10, baseline-aligned (under the name when it wraps). One rule
  (`kindOf`), shared with the kind filter, the first that applies: **compose** (source Compose or a kept
  file), **database** (a Postgres backup, or an image named postgres, mysql, mariadb, redis or valkey: the
  last path segment before the tag or digest), **volume** (any volume), else nothing: an image app has no
  word.
- **Who deployed**: one set of words (`deployWho`), lowercase, for the second line of an Activity row
  ("`<who>` · when"), the history entry's meta line and the app's lede. An origin says "pushed to `main`
  by ana · `4e0a77a`"; a promotion "promoted from `staging`"; the console "from the console"; the API
  "through the API" and, when the deployment recorded the token, "through the API by `ci-github`"; the
  webhook "by the webhook". The entry's meta reads "pushed to `main` by ana · `4e0a77a` · run · 3 minutes
  ago · took 42 s", the run a link (https only). The lede reads "Last deployed 26 minutes ago, promoted
  from `staging`." (no commit). Only the card capitalizes them or puts "Deployed" in front.
- **The stages strip.** Under the head line of a history entry that is going on (pending or running), is
  the app's newest, or failed or was reverted (its failed cell explains it): a panel of three cells
  (Queued, Roll out, Live), 18/20 padding, 1px line-1 between them. A cell is an 8px mark and the stage's name (500 15px;
  Readout White when done or active, quiet when still to come), and under it a mono 13px value, "—" when
  nothing. Marks: done disc, active half mark, to come ring, failed square. The active cell has a 2px
  Rolling underline. Queued: the wait ("2 s"), "waiting", or a failed square and "didn't start" when the
  deploy failed before Nomad had it ("superseded" when a newer one won). Roll out: "1 of 2 new copies
  healthy" while it runs (the card says the same; the running entry's progress line keeps both numbers:
  "2 of 2 new copies started, 1 healthy."), its duration, or "failed". Live: the time it ended ("14:03:05", the date in the `title`),
  and a ring and "—" for a deployment that failed or was reverted. Under 660px of room the cells stack, one
  line each. Each mark also says its meaning in words for a screen reader. An older healthy or superseded
  entry gets the same three stages as one line of quiet mono ("● Queued under 1 s · ● Roll out 28 s ·
  ● Live 06:28:21 UTC", wrapping) in the panel's place, and drops "took ..." from its meta, which the line
  carries. A reverted entry's raw Nomad line is prefixed "Nomad said: " (the words after it stay mono).
  A deployment that built from a Git repository (feature 050) has a fourth cell, **Build**, before Queued, in
  the same shape (the cells share the panel's width, and stack under the same 660px): "queued", "building 12 s"
  (active), "built in 41 s", a failed square and "failed", or a ring and "cancelled". Until the build has ended
  well, Queued reads "—"; after it, Queued counts from the build's end. Under the strip a quiet line says the
  commit (mono), its subject, the branch and a **Build log** link.
- **The Version cell** of an app that is rolling out reads `v5 → v6`: the arrow and the new version in
  quiet text (the arrow is for the eye; a screen reader hears "rolling out v6").
- **A rollback says what was deployed again.** After a revert Nomad's live version is a copy of an older
  one: "`v3` (`v1` again) keeps running." on the app, "rolled back to `v3` (`v1` again)" in the entry,
  and the same in the needs-you list. The older deployment is the newest healthy one before the failed
  one with a recorded definition and pinned images (the one Nomad's message names, when the history has
  it). When none matches, the wording stays "v3".

### Image findings (feature 044, at a glance)
**The Findings-Are-Debt Rule.** An outage is something happening now; a finding is debt with a known fix. Both
reach the owner, but the page leads with what is happening, so findings are quiet in three places and never a state.
- **Every app shows its count; only what can be acted on is marked and raised (an update, or a known exploited
  finding)** (feature 066, R3; task w9vf). The tag always counts critical, else high, whatever the notify level; the
  notify level decides only what is marked and raised (needs-you, the tag's mark, notifications). A finding you can
  act on asks for the action; a finding you can't is counted, never raised: no needs-you line and no mark, but the
  tag and the Security tab still tell the count, as do the Security tab's rows and Operator › Security.
- **One group, last.** The `image_vulnerable` items that can be acted on are one **Security** row at the end of the
  needs-you list, after every other item whatever its level: a native `<details>` with a stable id (`needs-security`),
  closed, the worst mark (failed when an update fixes a critical package or a known exploited one has no update, else
  warning) and a sentence for the updates ("**uptime-kuma** has an update that fixes 6 critical packages." or "**3
  apps** have updates that fix 14 critical and 2 high packages."), then, as its own sentence, the known exploited
  findings no update fixes ("**blog** has a known exploited vulnerability and no update."). Opened it has one line per
  app (its place label, "9 critical, 1 known exploited", **See the update**, or **Open findings** for a known exploited
  finding with none) and no package rows: the app's Security tab has those. An admin's head links to Operator ›
  Security. The API and the notifications keep one item per package.
- **Not trouble.** The headline and the state filter don't count an app whose only items are findings; a last clause
  names the findings, not a set of apps (an app with an outage can have findings too), and judges each app by its own
  worst level: "Updates fix critical vulnerabilities in 6 apps." when they share one, else "Updates fix vulnerabilities
  in 6 apps: critical in 5, high in 1.", and, after it, "A known exploited vulnerability in 1 app." for what no update
  fixes. Apps named in the headline are named by their name, never their ID.
- **A tag, never a second pill.** An app with findings has a second line in its Status cell, 4px under the pill: the
  worst level's count in mono 12px ("9 critical", "4 high"), then, when a scanned update exists, what it fixes ("191
  critical · update fixes 120", the same package count as the group's rows; a narrow column breaks it before "·",
  each part whole). The mark is drawn only when there is
  something to act on (an update, or a known exploited finding): ■ for critical, ◆ for high, in the level's hue.
  Without it the tag is a plain fact in Body Text, like the version or the image: no warning, which would bring the
  alarm back, and no idle ○, which means stopped or never run (task w9vf). No ground and no border; a
  link to the app's Security tab (a plain span where the whole row is already a link, as on the project page).
  Nothing is drawn without findings: no "0". In the Operator table a row with a tag has 6px of block padding.
- **One line per app in the feed.** Live activity says an app's findings twice at most: when its first appear
  ("`uptime-kuma`: 9 fixable critical vulnerabilities found.", or "16 fixable vulnerabilities found: 12 critical, 4
  high.") and when its last goes ("Resolved: `uptime-kuma` has no fixable vulnerabilities left."). A package that appears or
  goes while the app already has findings adds no line, and no line names a package (task 9h5g).
- **One count.** The group and the headline count the packages of the needs-you items the page already reads (at
  the notify level, actionable); the tag and the Security tab's number count every package with a fixable critical or
  high finding, whatever the notify level (`Attention.Findings`), not the scans (`ImageScans`). Both leave out stopped
  apps and apply the viewer's visibility, so every place counts the same packages.

### The project page (feature 027.5)
Values from `specs/027.5-project-page/contracts/project-screen.md`, the handoff's `ProjectScreen`. A
project's page, `/projects/{project}` (`?env=<environment>`), leads with the apps; the forms that used to be it
(display name, Add environment, the deletes) are on `/projects/{project}/settings`.
- **Header.** Gap 18 between the title row and the tabs row. The title row: the h1 in **sans 500 26px
  Readout White** (a project is a name the owner typed, not a Nomad name, so not the app title's mono), the
  project's name in mono 15px muted beside it when it says something else than the display name (nothing for
  `Default`), then one group (`cv-pj-actions`, pushed right, wrapping together under the title) of two
  secondary sm buttons: "Project settings" (the `settings` icon) and "New app here" (the `plus` icon, to New
  app with this environment chosen; the top bar's "New app" stays the page's one primary action). The tabs row
  is a `<nav aria-label="Environments">`: gap 8, wrapping, a Hairline under it, 14px padding. Each environment
  is a link badge (`EnvBadge`): 24px tall, 0 9px, 2px corners, mono 500 12px, Body Text on no ground with a 1px
  Line border; the **current** one (`aria-current="page"`) wins on every channel: Readout White text, Raised
  Control's third ground and the stronger Line (production gets no special color). Hover changes the ground
  only. On a coarse pointer a badge is 44px tall, like the nav items. Then "+ Environment", a secondary sm
  button to the settings page's Add environment. The row is drawn with one environment: it is the page that
  grows a project. `?env=` names the environment; an unknown one (deleted meanwhile) is production when the
  project has it, else its first, with no error.
- **The table.** A label "Apps · N", then a panel of rows; each row is **one link** to the app. Grid
  `minmax(0,1.3fr) 150px 90px minmax(0,1.3fr) 150px`, column gap 16, padding 0 18, min-height 48: the name (the
  Apps home's cell: mono 500 14px and the kind word), the quiet sm pill with the console's words, the
  **copy marks**, the address, and the version with when. Problems sort first. The panel is a container: under
  720px of its own width a row is two lines (name, kind, pill and the copy marks; then the address and the
  version), and nothing scrolls sideways at 390px.
- **Copy marks.** One 7px mark per wanted copy, gap 4, from the app's per-service counts (no call to Nomad for
  a list): the healthy ones ● first, then the rest in the app's kind: ◐ while it rolls out, ◆ when it is short
  of copies, ■ when nothing runs, ○ when it is stopped. Services are groups 8px apart, each titled with its
  service's name when there are several. Over 12 copies the cell says "N copies" in muted mono 12px; an app
  never deployed or not defined draws "—". A screen reader hears "2 of 2 copies healthy" (or "none").
- **Address and version.** The first domain in mono 13px Body Text, cut with an ellipsis (`title` holds it),
  " +2" after it in muted text when there are more, "no address" muted when none; text, not a link, because the
  row is the link. The version is right-aligned mono 13px muted: `v7 · 2 hours ago`, `v5 → v6` while rolling
  out (the arrow is for the eye), "—" when never deployed.
- **The rail** (the console's 400px, stacking under the table at its breakpoint) has up to three sections,
  in the Problems-First order, 28 apart, each a label and a panel 10 apart. **Needs you** leads: the home's
  rows for the environment's items only (the host's items stay on the home), without the place before the
  app's name, not drawn with none. **Environment**: a panel with 18 padding and a two-column grid (keys in
  Label Text, values in Body Text, 12px/18px gaps; under 640px each key sits over its value) with Deploys (how
  the environment was last deployed, in the console's who-words capitalized and followed by "· when", which
  never breaks: "Pushed to `main` by ana · 2 hours ago", "None yet"), Addresses and, for each other
  environment, "Promote to `<env>`" with one secondary sm link per app that can be promoted there (the
  header's cheap test, an app of the same name in the target, and the person's deploy level on that app, as
  the header asks; a row with no app is left out; the promotion plan is never run to draw a page). There is
  no Apps row: the table's label and the needs-you list say it. **Deploys in `<env>`**: the
  Activity rows for the environment's newest 10 deployments without the `Where` prefix, or "No deploys in
  `<env>` yet.".
- **Settings** (`/projects/{project}/settings`). The sections (Display name, Environments, Backups go to, Deploy token,
  Previews, Add environment, Delete project) are each capped at the same 640px (`cv-narrow`). The lede doesn't link back
  (the crumb does). The closed Delete project panel says "The project has to be empty first: no app is deleted
  for you." before its `Delete project…` button; the confirmation keeps its own text.
  **Deploy token** (`#deploy-token`, between Backups go to and Previews; task kptz) makes a deploy token for the
  whole project or one environment: Name, Expires (optional) and Deploy to, with Settings › API tokens' labels, hints and
  refusals (under the field at fault, which gets `aria-invalid` and the cursor). Every environment is preselected,
  then the non-preview environments where the person deploys; after a refused environment the select no longer offers,
  it starts on a disabled "Choose an environment" and is required, so a second press can't widen the token. The token is shown once, in the answer that makes it,
  like the app's, and is listed and revoked in Settings › API tokens, not here. A person who maintains the project gets
  the form; one who only deploys gets a sentence that points to Settings › API tokens; a viewer, or a person who deploys
  nowhere, gets no section. `#deploy-token` clears the sticky bar (`scroll-margin-top: calc(52px + 12px)`).
- **Back to the tab.** An app's project crumb, its environment crumb (a link only when it isn't the last) and
  the app header's back arrow lead to `/projects/{project}?env={environment}`.
- **Live.** The table and the rail are two regions, each reloaded from its own `/parts/projects/{project}/...`
  route; the header and the tabs sit outside both.
- **Left out, and why.** The handoff's branch and deploy rule (they live in CI), shared variables (Phase 4's
  `VariablesScreen`), a Backups workspace page (its own contract), and "Add service" (it reads "New app here":
  one App is one Nomad job, and the console never calls an app a service).

### Schedules (feature 022, page 5)
Values from `specs/022-schedules/contracts/schedules-screen.md`. A workspace page, `/schedules`: the
sidebar's third Workspace item (`clock` icon), current on every `/schedules…` page.
- **The time rule.** Every clock time the console draws (a schedule's next run, a run's start, the form's
  preview, a backup's time, the deployment entry's Live stage) is a `<time class="cv-clock"
  datetime="…Z">` whose text is UTC first and named: "14:15 UTC", with the console's relative-day words
  computed in UTC on the server ("tomorrow 02:00 UTC", "yesterday 14:00 UTC", "in 2 d · Sun 03:00 UTC",
  "3 d ago · Tue 09:30 UTC", beyond a week the short date "Nov 29 18:11 UTC", with the year only in another
  year, as every date the console writes). One helper (`clockOf` in `view.go`, the `clock`
  template) makes them. `static/js/localtime.js`, ours and listed in `tools/ui-vendor.versions` with its
  sum, adds the viewer's local time after each in fg-3, " · 16:15 local", in the shape the element's
  `data-local` names (time, time with seconds, weekday, date; a time whose local day isn't its UTC day
  gains the weekday). It never names the zone: the word is "local". A list of times (the preview's next
  three runs) says "UTC" once after the list and gets one " · 16:15 · 16:30 · 16:45 local". Without
  script the UTC text stands alone and is right. Clock times are mono with tabular figures, and the UTC text never breaks before "UTC" (`white-space: nowrap` on the `<time>`). In the table's Next and Last run cells (`data-local-line`) the local time is a line of its own under the UTC one, fg-3, with no separator ("Mon 03:00 local" under "in 2 d · Mon 09:00 UTC"); the count line keeps its one-line form. A title's clock (`data-local="none"`) gets no local time.
- **Page head** (Settings' shape): "Schedules" 30px, the sentence "Commands that run on a timer in a
  fresh copy of an app, then stop. Times are UTC." (the script adds "Your local time is shown beside
  them."), New schedule (primary small, plus). Then the filter (a project select only with more than
  one project, the app select, Apply, Clear) and the count line in 13px mono fg-3: "7 schedules · 1
  failing · next run 14:15 UTC" ("none failing", "no runs scheduled").
- **The table:** a 38px ink-2 head, columns `14px 14px minmax(0, 1.3fr) minmax(0, 1.2fr) 170px 170px
  minmax(120px, 200px)`, gap 18, every cell `min-width: 0` so the grid shrinks (the command line and cron line cut or wrap, never push the page wider). Each row is a native `<details>` (`id="schedule-<id>"`; `console.js` keeps a
  refreshed region's rows as open or closed as they were): chevron, a 9px mark (half disc while a run
  goes, ring when paused or never run, else the newest run's: disc, square, diamond for a skipped slot),
  the name (500 14px mono) with a small pill ("running now", "paused", "last run failed") over "app ·
  service · command" (12px mono fg-3, one line), the words over the cron line (fg-4), Next, Last run
  ("started 14:00:02 UTC" over a 120×4 `<meter>` of the usual time, or the time over "took 48 s" /
  "stopped at 5 min"), and the last 14 runs as 7px marks 4px apart, oldest first, each a link to its
  run (`role="group"`, "Last runs, oldest first"). Sorted failed, running, next run, paused. The first
  row opens by itself when its last run failed; `?open=` and `?created=` open another.
- **The detail** (ink-0, `minmax(0, 1.2fr) minmax(0, 1fr)`, padding 16 18 20 82): the state sentence
  (a failure's cause from a fixed table with "3 of the last 4 runs failed the same way.", "Running for 1
  min 20 s. Usually takes 48 s.", "Paused 3 days ago.", "Last run finished in 48 s." (no "The", no colon), "Couldn't start: no `sh` in the image." (the run's stored reason, a backticked program in mono) and the skip note quieter), "How long each run
  took" as bars 56px tall at most (fg-3 ok, ember for every failed kind, a stop at the limit too (its title and
  the caption tell the limit: "yesterday 14:00 · stopped at 5 min"), a 2px line-2 stub for a skip, the only
  other look; heights
  in fourteen 4px classes, since the policy allows no style attribute) over "usually 48 s · stops at 5
  min" ("no completed runs · stops at 5 min" when runs exist but none finished ok, "no runs yet" only
  when there are none); then the facts grid (130px keys at every width; the project fact is the project's
  display name as the crumbs say it, "Shop / production", and is left out in Default's production) and the
  buttons: Stop this run (a confirmation) while a run goes, else Run now (primary only in the row the page
  opened by itself, the first failed one; secondary in a row the owner opens with `?open=`, `?created=` or
  `?saved=`, and in every other), Logs of last run, Pause or Resume, Edit, Delete… (a confirmation). A
  confirmation opens over what is below. A built-in (a service's backup, "web backup", "pg_dump →
  backups") has "Made by Backups…" and one button, Change in Backups (no Logs: the Backups tab shows
  its runs), and its marks link to that tab. The row's command line is one line with an ellipsis at every
  width; the detail holds the whole command.
- **A run's page:** the crumbs "Schedules / rates-sync" (both links), the title "`rates-sync` ·
  yesterday 14:00 UTC" (UTC only; the meta line has the local time), the run's sentence, "started … · took … · `web`
  of `booking-api` · v24", "Still running: reload for more." while it goes, and the output as the Logs
  tab draws it without the copy column: stdout, then stderr marked, the cut line when a stream lost its
  start, "No output." It is never cached, and no other page holds a run's output.
- **The form** (New schedule, Edit): Settings' setting rows in one panel, 1180px at most: Name, Run
  inside (the app select, stopped apps disabled; the service select of a picked app with several, or
  every app's services as "app › service" until one is picked), Command (2-row mono textarea), When
  (a sans field and a Check submit, the four presets as 26px chips that are links, the preview box:
  cron, next, timezone, or "Couldn't read that…"), Limits (Stop after, Memory, the skip box), Create
  or Save and Cancel. A refused submit draws the form again with the reason under its field. The text
  controls (Name, Command, When, the preview) are 560px and the selects 360, so their right edge is one
  line; Limits is two columns of 274px (560 with the 12px gap). When the schedule exists (Edit), Run inside
  is text, "`web` of `clock`" in mono (it can't move; hidden inputs carry the values), not selects. The
  When hint says what the typed time of day is locally ("09:00 UTC is 11:00 local today"), worked out on the
  first of the preview's next runs when the page has them, else on the next day that time comes, so a
  clock change never gives two local times for one schedule.
- **Configure** gains a Schedules panel after Variables & secrets: "`name` · words" lines, each after a
  7px mark (the row's mark: disc ok, square failed, half disc running, ring paused or never run; failing
  lines first, then the list's order), "No schedules." or the note "6 schedules · 2 failing" ("1
  schedule", "none failing") as a link to `/schedules?app=<id>`, then Manage schedules and New schedule.
- **Narrow:** under 900px of room a row folds (mark, name and pill; app and command; Runs, Next and
  Last run as label and value; the strip on its own line) and the detail stacks; the form's rows stack
  under 640px (page 3's rule).

### Domains (feature 023, page 6)
Values from `specs/023-domains/contracts/domains-screen.md`. A workspace page, `/domains`: the sidebar's
fourth Workspace item (`globe` icon, after Schedules), current on every `/domains…` page. The app's Domains
page (`/apps/{id}/domains`) draws the same rows, detail and Add panel from the same template
(`templates/domains.html`), filtered to the app, its head sentence ending with the link "All domains".
- **The states.** Each row's state comes from Caravana's own last check (DNS against this host's
  addresses, and the certificate Traefik's edge presents), cached and refreshed every minute while a
  domains page is open. Marks and words, in the order the list sorts them (problems first, then live, then
  idle, by host within): ■ "DNS points elsewhere"; ◆ "certificate expiring"; ◆ "no DNS record"; ◐ "getting
  certificate"; ● "live · HTTPS"; ○ "Traefik's own certificate" (the lab, or a host installed without Let's
  Encrypt); ○ "redirects to `<host>`" (the other half of a www pair); ○ "app stopped" / "not deployed" (the
  app isn't served, whatever the last check said); ○ "couldn't check", or "not checked yet" for a row never
  checked. The words are `edge.State.Words()`; the console words the redirect target, the not-served reason
  and the never-checked row. **A redirect row sorts directly under the host it redirects to** (a www pair
  reads together; `redirectsUnderTargets`), whatever its own state; one whose target isn't listed keeps its
  place.
- **One state table** (`internal/ui/domainstates.go`, `domainStates`): state → mark, pill words, the Certificate
  column's words when there is no date ("waiting for Let's Encrypt", "Traefik's own", "—"), the Certificates
  table's expiry words, and the fixed detail sentence. The list, the Add panel's check lines and Settings ›
  Certificates all read it: a DNS or certificate result is first named as the state it gives (`dnsState`,
  `certState`), so "no DNS record" is ◆ with the same words in the list, the check line and the count, a pending
  certificate says "waiting for Let's Encrypt" everywhere, and a certificate that couldn't be read is ○ "couldn't
  check", never ■. A test holds the three places to the table, and the table to `edge.State`.
- **Needs-you items** lead with the app, as every item does (its place first, then a colon): "blog: `example.com`
  points at 104.20.23.154, which isn't this host." and "blog: the certificate for `example.com` expires in 6 days and
  hasn't been renewed."; the Domains page's own banners, which are on the domain's page, start with the domain.
- **Page head** (Settings' shape): "Domains" 30px, "Every address people use to reach your apps.
  Certificates are issued and renewed for you." and Add domain (primary small, plus, a link to `#add`). Then
  the filter (Schedules': a project select only with more than one project, the app select, Apply, Clear)
  and the count line, 13px mono fg-3: "12 domains · 2 need you · 1 getting a certificate", "· all healthy"
  only when every row is live or redirects.
- **Banners:** above the table, one per DNS-elsewhere or expiring row, at most three, then "and N more" (a
  link to the first row without a banner). A panel, padding 16 18, grid `14px minmax(0, 1fr) auto`, gap 14:
  a 9px mark, the sentence (15px fg-1: "`a.example.com` points at `185.199.108.153`, which isn't this
  host." / "`b.example.com` expires in 6 days and hasn't been renewed.") over its fixed explanation (14px
  fg-2), and Check again (secondary small, a post that checks the host now and comes back with its row
  open). There is no retry into ACME: Traefik retries on its own.
- **The table:** a 38px ink-2 head "Domain · Status · Goes to · Certificate", columns `14px minmax(0, 1.6fr)
  190px minmax(0, 1.2fr) 150px 36px`, gap 18, padding 0 18, rows 52px at least with 1px line-1 dividers, every
  cell `min-width: 0` (the fixed 190px and 150px tracks are `minmax(0, …)` too). An open row's facts grid is `minmax(0, 90px) minmax(0, 1fr)`
  (110px for a live domain); its keys and values, the state sentence and the notes wrap with `overflow-wrap: anywhere`, so a
  four-address "now" value or a long host never widens the page at any width from 390 up. Each row is a native `<details id="domain-<host>">` (console.js keeps it open or
  closed across a refresh); the open row has the ink-2 ground. Cells: the chevron; the host (500 14px mono,
  one line, ellipsis) with a 12px lock (fg-3, `title` "Team only") for a Team-only domain and its path
  (`/api`, 12px mono fg-3); the quiet small pill (no ground, edge or padding); Goes to (13px mono fg-2:
  "`booking-api` `:8080 · production`", the port and environment fg-3, "`hollo` › `web`" when the app has
  several services, "`Shop` › `web` :80 · staging" when the app is outside Default › production (the project's
  display name, as the rail names it, since two projects may each have a `web`), "→ `example.com`" for a
  redirect row); the certificate (12px mono fg-3: "renews in 61 d",
  which is the expiry less the 30 days ACME renews before, "expires in 6 d" in the warn hue when expiring,
  "Traefik's own", "—"; the expiry date in the `title`); the `external-link` icon link ("Open
  https://<host>"). The first row whose state needs the owner (■ or ◆) opens by itself; `?open=<host>`
  opens another. Empty: "No domains yet. Give an app a domain and HTTPS is set up for it." with Add
  domain. Footer 13px fg-3: "Checks run every minute while this page is open, and every 15 minutes otherwise.
  Certificates come from Let's Encrypt and renew by themselves." (the watcher checks every 60 s only while a
  domains page's stream is open)
- **The detail** (ink-0, grid `minmax(0, 1fr) minmax(0, 1fr)`, gap 24, padding 18 18 20 46, a line-1 bottom):
  the left column by state: DNS elsewhere has its sentence ("The domain points at …, which isn't this host.
  Until it changes, caravana can't get a certificate and visitors won't reach `<app>`.") and a facts grid
  with 90px keys (now, in the failed hue; should be; last check "40 s ago · checks every minute while this page is open");
  expiring has its sentence and Check again; Traefik's own a quiet sentence, and getting a certificate one with
  **Open it once** (a link to `https://<host>/`, new tab, `rel="noopener"`: Traefik asks Let's Encrypt for the
  certificate on the first request it gets); no
  DNS record "No DNS record yet. Add this record where you manage DNS:" and the record box; live and
  redirect a facts grid with 110px keys (certificate "Let's Encrypt · renews in 61 d · expires
  `<clock time>`", DNS "A → 203.0.113.1", router "`<app>-<service>`" or "`<app>-<service>-<hash8>` (its own,
  for its options)", checked); not served "The app is stopped: start it to serve this domain." / "Nothing
  is deployed yet." with a link. **A problem is said once:** when a row's banner is on the page (at most three),
  its detail drops the sentence the banner already says and the second Check again. A DNS-elsewhere row leads with
  "Change the record to:" and the record box (A · Name per `DNSRecordName` · this host's address, the box a
  no-record row draws), then "now" (the failed hue) and "last check"; an expiring one keeps its facts (certificate,
  DNS, checked). A row beyond the three banners keeps its sentence and its Check again. A DNS-elsewhere row has no
  external-link icon: it would open whatever DNS points at today. The expiry is a clock time (the time rule); "checked" is relative ("40 s
  ago" under a minute). The right column is "Options" (a Label), a form of its own (below), then Remove… and
  New password; or why there is none (a stopped app, a redirect row). A row, banner or detail never holds a
  password or a hash.
- **The Options form** (one `<form method="post" action="/domains/<host>/options">` per row, on `/domains` and
  on the app's page, carrying the app, the service, the page's revision and, on the app's page, `page=app`; it
  works without script and saves with a button, never on toggle): Force HTTPS first, a locked-on switch with
  "On for every domain." under it in 13px fg-3 (not a field); **Team only (a shared password)**; the redirect
  switch, worded by what it redirects: "Redirect `example.com` here" on a `www.` host, "Redirect
  `www.example.com` here" on an apex, absent on any other host; **Path**, the 32px mono field with "Only
  requests under this path reach the app; the path is kept. Saving deploys the app." under it; **Save and deploy** (primary small).
  Each switch is a checkbox with `role="switch"` and `.cv-switch`, its label wrapping it, so the whole line
  is the target. A refused path draws the row's form again with what was typed and the reason under the field
  (the row opens). Below the form, **Remove…** (a confirmation, "Remove and deploy") and, for a Team-only
  domain, **New password** (a confirmation: "The old password stops working at once. The new one is shown
  once."); each is a form of its own, since forms don't nest. **Inline confirmations:** both open in the
  flow, never as an overlay: an open one takes its whole line (`flex-basis: 100%`), its form a block under
  its button (ink-1, 26rem at most) that pushes the row down, and the other button wraps under it, so
  nothing clips at any width. Turning Team only on, or New password, answers
  200 with the shown-once panel above the page ("Copy the password for `<host>` now. User name `team`.", the
  value in a box that selects whole, Copy hidden without script): the password is in no address, no later page
  and no log. A Team-only domain says "Visitors sign in as `team`." in 13px fg-3 above New password. The panel and
  every sentence write "caravana" in lowercase. A stopped app's rows show "The app is stopped: start it first." in place of the form.
- **Domains go to** (Configure's Source): a service with several ports and domains has a select of its ports
  ("http · :80") after Image; saving sets the port of every one of its domains and nothing else of them. A
  service with one port has the Container port input, as before.
- **The switch** (the Options form's): a checkbox drawn as one, `.cv-switch`, 30×18, radius 9. Off: ink-2
  ground, line-2 edge, a 12px fg-3 knob; on: the healthy ground, edge and knob, moved 12px (the handoff's
  hue, for a real switch). **The locked switch** (Force HTTPS: on, disabled, "On for every domain.") is drawn
  in fg-3, knob and ground (the ground fg-3 at 22%, the edge at 45%), so it reads as fixed, not as a choice
  that is on. Saved by a button, never on toggle.
- **The record box** (page 2's, keys 80px): Type, Name, Value per record, one group for the A record and
  one for the AAAA when this host has a public IPv6 address, a line-2 rule between groups. Name is "@" for an
  apex (one dot), else the first label, "@ or the first label" before a host is typed; Value is the address,
  or "this host's public IP address" in sans fg-2 when none is known.
- **Add a domain** (`#add`, a panel, padding 22, gap 22, "Add a domain" 500 18px): Domain (mono; capitals are
  read as lowercase, since DNS names are case-insensitive: "Shop.Example.COM" is `shop.example.com`, never refused for
  its case, and the API does the same), Sends
  traffic to (the app select, stopped apps disabled and an app with no HTTP port disabled as "(no HTTP port)";
  the service select only once an app is picked: picking one fetches `/parts/domains/add-service?app=` into
  `#domain-service-field` (a `display: contents` wrapper) and, without script, Check now draws it; before a
  pick the words "The app's first service. An app with several offers them here once it is picked." stand there
  and the post goes to the app's first HTTP service; one service's port as text, "`:8080`, set in Configure";
  on an app's page the app as text). **Not an HTTP port:** a service whose port is 5432, 3306, 6379, 27017, 5672
  or 11211, or that has a TCP-only health check and an image naming postgres, mysql, mariadb, redis, mongo,
  rabbitmq or memcached, is listed disabled as "db · :5432 · not an HTTP port" (`notHTTPPort`; the console's
  guess, never a refusal: the API takes any port). The filter's project select and every app select name an app
  outside Default › production the same way, "Shop / staging / web" (the project's display name, the
  environment, the name; `places.appLabel`, which Schedules uses too). Path (optional, mono), "Point it at
  caravana" with the record box and "The root of a domain needs an A record. A subdomain can use one too.",
  then Check: two lines of 14px, each an 8px mark and words, a 13px fg-3 reason under them. Before a check
  both are rings in fg-3; Check now (a submit of its own, `action=check`) runs the check on the post and
  answers 303 to the same page (`/domains` or `/apps/{id}/domains`) with `?checked=<host>#add`, so the
  browser lands on the panel and a reload doesn't post again; the page draws the panel from the check the
  console kept for that host for 60 seconds (with what was typed: the app, the service, the path), with ● or
  ■ or ◆ "DNS points at caravana" ("points at `185.…`" ■, "no DNS record" ◆) and the certificate line ("issued after
  you add it" for a new host, else its state). An unknown or expired `checked` draws the empty panel; a host
  that isn't a name is still refused in place (422) with the reason under the field. Add domain and deploy is primary when DNS was checked and
  points here or no check ran, secondary otherwise, and always there: the list shows the rest. Cancel is a link to
  the page itself (`/domains` or `/apps/{id}/domains`), without the panel's fragment. A refusal
  draws the form again with the reason under its field: another app's host (naming it), the console's own
  host, a host that isn't one, a bad path.
- **Live refresh swaps per row, never the forms.** The region's own swap is `none`. A notice (`sse:domains`) makes
  it fetch `/parts/domains` with `known`, a short key of the hosts it was drawn with (a hidden `#domains-known`
  inside the region, taken by `hx-include`). While the key still names the hosts there are, the answer is
  out-of-band fragments (`hx-swap-oob`) for the summary above the table (`#domains-summary`: count line, banners),
  each row's cells (`#domain-status-<host>`: host, status, Goes to, certificate, open link; a wrapper with
  `display: contents`) and each row's left column (`#domain-left-<host>`: the state's sentence, facts and its
  buttons), and nothing else. The Options form, Remove…, New password and the Add panel are never in it, so a
  refresh never takes what is being typed or closes what is open. When a host was added or removed the answer is
  the whole region with `HX-Reswap: innerHTML`; console.js puts back which `<details>` were open, by id. Every
  `<details>` on these pages has a stable id (`domain-<host>`, `domain-remove-<host>`, `domain-password-<host>`).
- **Narrow:** under 900px of room a row folds (chevron, host and the open link; then Status, Goes to and
  Certificate as label and value) and the detail stacks. Below 640px the banner stacks too: the mark and the
  text, then Check again under the text.

### Logs (feature 024, page 7)
Values from `specs/024-logs/contracts/logs-screen.md`. A workspace page, `/logs`: the sidebar's Workspace
group gains Logs (`scroll-text` icon, after Domains), current on every `/logs…` page. The app's Logs tab
(`/apps/{id}/logs`) is the same page from the same template, filtered to the app, its head sentence ending
with the link "All logs"; it replaces the Log view above (its Copy and Stream selects go: a copy is a rail
entry, the stream is in the open row). Caravana stores no lines: every read goes to Nomad's log files.
- **The shape.** `<main class="cv-page cv-page-logs">`, a container (`cvlogs`) with padding 30 26 48 and gap 18:
  the head, the filter row, then two columns, grid `220px minmax(0, 1fr)` with gap 20: the rail, and a main
  column of the histogram, the stream and the footer. The head is the page-3 shape (`.cv-lhead`): "Logs" 30px,
  "Output from every copy of every service, newest first. Deploys show up in the stream." in the lede, and at
  the right the range bar (15 min · 1 h · 24 h · 7 d) and Live / Paused. The console never says "ship".
- **The segmented bar** (`.cv-seg`, items `.cv-seg-item`): the handoff's, now the console's own: 2px padding,
  radius 4, ink-1 ground, 1px line-1; items 30px, 0 12px, radius 3, 500 13px mono, the chosen one (`.cv-on` or
  `aria-current="true"`) on ink-3 in fg-1, the others fg-3. Items are links of a GET form. A chooser with one
  choice isn't drawn (no project or environment bar while only Default › production exists).
- **Live / Paused** (`.cv-livebtn`, a toggle with `aria-pressed`): primary with the `pause` icon while live,
  secondary with `play` while paused; its `title` says the action ("Pause following" while live, "Follow new
  lines" while paused), the label the state. The console's generic pressed look (a lighter ground and a bar) does not
  apply here: the live state is the primary button itself.
- **The filter row** (`.cv-logfilter`, wraps, gap 10): the place bars, a 1px line-2 divider 22px tall
  (`.cv-logfilter-div`), the search field, the level chips. **Search** (`.cv-logsearch`): flex 1, 280px at
  least, 36px, ink-1 ground, 1px line-2, radius 4, a 14px `search` icon in fg-3, the input 400 14px mono,
  "N lines" 12px mono fg-3 at its right end once a search is set (`.cv-logsearch-n`); Enter applies through a
  visually hidden submit. **Level chips** (`.cv-lvlchip`, 30px, 0 10px, radius 4, 500 12px mono, gap 6): on
  (`.cv-on`) is ink-2 with a 1px line-3 edge and wears the level's hue (`.cv-lvl-error` failed, `.cv-lvl-warn`
  warn, `.cv-lvl-info` fg-2, `.cv-lvl-debug` fg-2); off is transparent with a line-1 edge in fg-3 (it is an
  operable toggle, so text, never fg-4: 028's critique); error and
  warn carry their count in fg-3 (`.cv-lvlchip-n`) while they are on: the range's count, the histogram's own
  numbers (every line of the range that passed the filters, folded or not), not the rows the stream holds.
  Defaults: error, warn, info on, debug off. Each chip is a
  link that flips its level in the query. The state is also in the words ("error 2" over a chip that is on
  or off by its edge and ground), never by hue alone: an off chip has no hue at all.
- **The services rail** (`<nav aria-label="Services">`, `.cv-lograil`, sticky at top 72): a Label "Services",
  then 32px items (`.cv-lrailitem`, 0 10px, radius 4, gap 10, 400 13px mono): "all services" first with an
  8px ring (`.cv-svcring`), then per app a group head (`.cv-lrailgroup`, the app's name as a Label, drawn only
  when the environment has more than one app) and its services, each with an 8px square of its hue
  (`.cv-svchue`) and its copy count at the right (`.cv-lrailitem-n`, 11px fg-4). The chosen item is ink-2 in
  fg-1, the others fg-2. Under the chosen service its copies are listed, indented 28px (`.cv-lrailcopies`,
  `.cv-lrailcopy`, 12px mono); a copy that is gone reads "(gone)" (`.cv-lgone`) and keeps its lines. Under
  900px the group heads are hidden, so when the rail has more than one app each item carries its app's name
  before the service (`.cv-lrailapp`, "blog/web", fg-3, hidden wide where the group head says it): eight chips
  named "web" would differ by hue alone.
- **The service hue** is the console's one color of identity. Everywhere else a hue says status; here six
  low-chroma hues tell services apart: `oklch(0.78 0.08 250)`, `(0.78 0.09 300)`, `(0.80 0.07 200)`,
  `(0.80 0.08 150)`, `(0.80 0.08 80)` and `(0.78 0.08 20)` in dark, and in light the same six angles
  dark enough to set a name in, `(0.500 0.095 250)`, `(0.500 0.100 300)`, `(0.515 0.080 200)`,
  `(0.515 0.095 150)`, `(0.520 0.095 80)` and `(0.510 0.105 20)` (each at least 4.5:1 on the panel and on
  the chosen rail item), as the tokens `--color-hue-0` to `-5` read by `.cv-hue-0` to `.cv-hue-5`, picked by a stable
  hash of `<app>/<service>` (the same service has the same hue on every page, after every refresh, whatever
  else is listed). A hue is set once on the rail item or the row as a custom property; the square
  (`.cv-svchue`) and the name (`.cv-svcname`) read it. None is a status hue's exact value (they are low in chroma, 0.07 to 0.09, and sit at
  lightness 0.78 to 0.80; the nearest, `(0.78 0.09 300)`, is a step darker than the rolling hue's
  `(0.84 0.09 300)`, which is why a name in it never reads as a rolling mark; in light hue-0 and healthy share
  the angle 250 and differ in chroma, 0.095 against 0.135), and the exception is
  only for the service's name and square: never for a mark, a pill, a border or a background. Hues repeat
  beyond six services; the name beside the square is what identifies, the color only helps.
- **The histogram** (`.cv-hist`, a panel, padding 14 16 10) is the console's one SVG chart, and the one place
  the console draws a chart with elements instead of `<meter>`: `<svg class="cv-hist-svg" viewBox="0 0 300 48"
  preserveAspectRatio="none" role="img" aria-labelledby=…>` 48px tall, 30 bins of equal time (the range / 30),
  one `<rect>` per bar part with `x`, `y`, `width` and `height` as attributes and the colors from classes,
  never a `style` attribute (the page's policy forbids it) and no script. A bar is `.cv-hbar` (`--color-bar`: ink-3
  in dark, and in light Dim Mark's value, since ink-3 on the white panel would be 1.2:1; hover one step stronger) with the
  error share on top as `.cv-hbar-err` (failed); its height is count / the busiest bin × 44, at least 2px when
  non-zero; an empty bin is a 2px stub (`.cv-hbar-empty`, line-2). **A bin older than what was read is never
  zero**: it is `.cv-hbar-unread`, a dashed outline over a faint ground, with the `title` "not read: older output
  wasn't loaded", and the axis says "read from 14:21 UTC" (`.cv-hlabel-read`). Strokes use
  `vector-effect: non-scaling-stroke`, so the squeeze doesn't thicken them. Deploy markers are 1px dashed
  vertical `<line>`s (`.cv-hmark`, rolling; `.cv-hmark-failed` for a failed deploy) with a `<title>` "v24
  rolling out" / "v24 live" (v0 is a version: "v0 rolling out"). A visually hidden table (its first column "From
  (UTC)") carries the same numbers for a screen reader, and the SVG's
  label is a sentence ("612 lines in the last 15 minutes, 4 errors, 1 deploy"). Under it, a row of 11px mono
  fg-3 (`.cv-hlabels`; text, so not fg-4): the range's start ("13:49 UTC"), the deploy's name in rolling under its marker
  (`.cv-hlabel-deploy`: one deployment's markers are one label, "┆ chatter v0 rolling out · live"; several
  deployments say the newest and how many others, "┆ chatter v2 and 1 more"), "now" at the right
  (`.cv-hlabel-end`). With no lines: the empty bars and "no lines in
  this range" (`.cv-hist-empty`).
- **The stream** (`.cv-logstream`: ink-0 ground, 1px line-1, radius 4; a container of its own, `cvstream`). Its
  head line (`.cv-lstreamhead`, 8 16, 400 12px mono): live, "◐ streaming from 8 copies" in rolling ("no copies running" when none do); paused,
  "paused · N new lines since" in fg-3 with a "Show" link; and at the right "times in UTC" in fg-4 (the
  stream's rows carry no zone of their own). When the stream holds the row cap, the head also says "newest 500
  lines · Show older" (`.cv-lstreamhead-cap`; Show older is the footer's link). An address that opens a line
  which isn't among the rows read (it scrolled out of the newest 500) draws no strip but a sentence under the
  head's line (`.cv-lstale`, a status): "That line isn't in what was read. Show older, or open the lines around
  it." with a "Lines around this" button that reads the lines from the id alone.
- **A row** (`.cv-lrow`, grid `104px 48px 190px minmax(0, 1fr) auto`, gap 12, baseline, padding 5 16, 400
  13px/20px mono; a link to `?…&open=<copy>-<n>#line-…`): the time (`.cv-ltime`, 12px, a `<time>` "14:03:41.208"
  in UTC, fg-3), the level (`.cv-llvl`, 12px, in its hue; `.cv-llvl-error` failed, `-warn` warn, `-info` fg-2,
  `-debug` fg-3), the service in its hue then the copy's short id (`.cv-lsvc`, `.cv-svcname`, `.cv-lcopy` 12px
  fg-4), the text (`.cv-ltext`, fg-1, one line, ellipsized; fg-3 on a `.cv-row-debug` row) and the `×N` chip
  (`.cv-repeat`, 500 11px mono fg-3, 3px 6px, radius 3, 1px line-2) when equal lines were folded. The text and
  its chip share one cell in the markup (`.cv-lbody`, `display: contents` wide, so the chip is the `auto`
  column). A row has `scroll-margin-top: 64px` (the 52px top bar and 12px), so a `#line-…` link lands below
  the bar.
- **The estimated time.** Real and estimated times are both fg-3 (the critique's ruling, replacing the research's
  fg-4: fg-4 is below AA for text, and an estimated time is the row's only time). A line that carried no time
  of its own takes the older line's before it, and its time (`.cv-time-est`) differs only by a leading "~" (the
  template writes the character, so it is in the text and in a copy) and the `title` "estimated: this line
  carried no time; taken from the line before it". Never "now" for an old line. fg-4 stays for non-text marks.
- **The error row** has a 7% failed tint (`.cv-row-error`, `oklch(0.68 0.17 40 / 0.07)`), the level word keeps
  its own failed hue, so the row never relies on the tint alone.
- **The fresh row** (a line that arrived while Live is on): a 5% fg-1 tint that fades out once in 600ms
  (`.cv-row-fresh`; the One Tick Rule, below). It is a veil laid over the row (a pseudo-element), not the row's
  ground, so an error row keeps its tint after the fade. Under reduced motion the veil is not drawn at all
  (the global rule that stops animations would leave it standing). The class is dropped on the next refresh, so
  a line is fresh once.
- **The anchor row** (`.cv-row-anchor`, and any `:target`): in "lines around this", the line the view is about
  has a 9% fg-1 tint and a 2px fg-1 bar at its left edge. It is white, not the accent: the accent is for
  focus and the current page. The "lines around this" view draws neither the range bar nor the level chips nor
  the search (it is every level, this copy only, unfiltered); the Live button stays.
- **The open row** (`.cv-row-open`, ink-1): its text wraps (`pre-wrap`, anywhere), and under it a strip
  (`.cv-rowstrip`, padding 8 16 10 180, ink-1, 1px line-1 top and bottom, flex, gap 8, wraps): Lines around
  this, Only `<service>` (secondary small links with `list` and `filter` icons), the row's own address in
  selectable 12px mono (`.cv-rowstrip-url`, for the no-script case: Copy link is only drawn with script), Raw
  for a JSON line (`.cv-rowraw`, a `<details>` with the line as received in a `pre`), and the error note when
  known ("Lines like this: first seen 09:12 UTC today, 3 times since.", 13px fg-3, `.cv-rowstrip-note`). The
  strip's first sentence names the app as a link to it ("On `stdout` of `chatter`/`web`, copy `4026d666`.";
  with one app in the read, "of `web` of `chatter`"). "Lines like this" compares the text with its time cut
  out and every run of digits collapsed to one placeholder, so "attempt 938" and "attempt 939" count together;
  "seen once in this range." when nothing else is like it ("in what was read" when the read is partial).
- **The deploy row** (`.cv-row-deploy`): flex, gap 12, padding 8 16, a rolling 8% tint between two 1px
  rolling-line rules, 500 13px/1.4 mono in rolling: the time (96px, fg-3, 400), the `rocket` icon at 13px, the
  sentence ("`supplier-gw` v24 started rolling out · pushed to `main` by ana · `4e0a77`", "v24 is live", "v24
  failed its health checks · rolled back to v23"; page 4's who-words); a link to the deployment's entry.
  `.cv-row-deploy-failed` takes the failed hues for a deploy that failed. A deploy row is never filtered out
  by level or search, only by service.
- **Under the rows:** "Older lines were dropped." and "Show older" (`.cv-lolder`), the empty sentences
  (`.cv-lempty`, 24 padding, 14px fg-3: "No lines match. Try a wider time range or turn on more levels." and, with
  no filter, "No output yet. New lines appear here."), and Nomad being down (`.cv-lerror`: the idle mark and
  "Nomad can't be reached right now, so logs can't be read." or, when Nomad didn't answer in time, "Nomad
  didn't answer in time, so logs can't be read.", the histogram its empty bars).
- **The footer** (`.cv-lfoot`, 13px fg-3): the retention sentence, "Kept as long as Nomad keeps them. Send
  them somewhere longer from Settings › Connections, later." (it names the later feature without a link: no
  connection exists yet, and the console doesn't link what isn't there), and Download (secondary small, the
  `download` icon, a link to `/logs/download?<the same query>`).
- **The "lines around this" view** adds one notice line above the stream (`.cv-laround`: "Around 14:03:39 UTC in
  copy `9a4d` of `supplier-gw`. Every level, this copy only." and a "Back to the stream" link).
- **Narrow:** under 900px of room (the page's container) the head stacks (title, sentence, then the range
  bar and Live on one line); the filter row wraps (the bars, the search field at full width, the level chips)
  and the divider goes; the rail becomes one scrolling row of chips above the stream, the chosen one first
  and, when a service is chosen, its copies right after it (the page-3 nav's fade at the right edge says the
  row goes on); the histogram keeps its height and its labels keep their ends. A row folds to two lines when
  the stream itself has under 640px (its own container, so the rule follows the room the rail leaves, not the
  viewport): time, level, service and copy; then the text, wrapping with no ellipsis, and the `×N` chip inline
  after the text's last word (`.cv-lbody` becomes one inline flow, so it never takes a third line); the open strip's padding drops to 16 and its buttons wrap. Every track is `minmax(0, …)` and long
  words break anywhere, so nothing scrolls sideways at 390px. On touch screens the bars, chips and rail items
  are 44px tall.

### Monitoring (feature 025, page 8)
Values from `specs/025-monitoring/contracts/monitoring-screen.md`. A workspace page, `/monitoring`: the sidebar's
Workspace group gains Monitoring (`activity` icon, after Logs). The first page that draws stored numbers: a
sampler writes one row a minute per service and for the host, and the page compares now with the same hour
of the earlier days. It is information, not a to-do list: an unusual service is never a needs-you item.
- **The shape.** `<main class="cv-page cv-page-mon">`, a container (`cvmon`) with padding 30 26 48 and gap 18:
  the head (`.cv-pagehead`, page 3's shape: "Monitoring" 30px, "How your apps are doing compared with their usual
  week. The shaded band is the same hour over the last 7 days." in the lede), the filter row, the issues panel
  (or its line), the four charts, the Apps section, "This host" (`id="host"`) and the footer. The filter row
  (`.cv-mnfilter`, wraps, gap 14) holds the project and environment bars (`.cv-seg`, only when there is more than
  one choice), a spacer (`.cv-mnfilter-spacer`) and the range bar 1 h · 6 h · 24 h · 7 d. Section heads
  (`.cv-mnsec`): the Label, its meta in 14px fg-2 (`.cv-mnsec-meta`) and tools at the right (`.cv-mnsec-tools`,
  the sort bar; `.cv-mnsec-link` for a link such as "Open monitoring").
- **The live refresh swaps by id, never the region.** `#mon-live`'s own swap is `none`. The metrics notice (once a
  minute) fetches `/parts/monitoring`, whose answer is out-of-band fragments (`hx-swap-oob="innerHTML:#id"`, as the
  Domains rows): the issues (`#mon-issues`), each chart (`#mon-chart-…`), the table's meta, the notices and the
  band note, and each row (`#mon-row-…`) while the rows on the page are the rows there are, in the same order
  (a key in `#mon-known` goes back with the request), else the whole table body (`#mon-table-slot`). The place,
  range and sort bars and the Apps head are in no answer, so keyboard focus (each link has an id, which htmx
  gives focus back to) and the pointer stay; `monitoring.js` cancels the swap of a chart that is being hovered. The
  Nomad notices sit above the region and are not a `role="status"`, so a screen reader doesn't hear them again each
  minute.
- **The issues panel** (`.cv-panel` holding `.cv-mnissues`): one row per unusual service
  (`.cv-mnissue`), grid `14px minmax(0, 1fr) auto`, gap 14, padding 16 18, 1px line-1 between rows. The mark is
  the 9px `cv-mark-lg`: ◆ warning, ■ failed (errors above 10% or memory above 98%).
  The sentence (`.cv-mnissue-text`, 15px/1.5 fg-1) has its numbers in weight 500 (`.cv-mnstrong`); under
  it the detail line (`.cv-mnissue-detail`, 12px/1.4 mono fg-3); at the right the action (`.cv-mnissue-act`, a
  secondary small button with the `scroll-text` icon, to Logs filtered). Under 640px the action drops under the
  text, aligned with it. With nothing unusual there is no panel, one line (`.cv-mncalm`: a 9px ● and "Everything
  in `Shop` / `production` is within its usual range."; ○ while the baseline is still being learned). The
  sentences state facts and never excuse a deploy: "It started 2 minutes after `supplier-gw` v24 rolled out" or
  "before", never "so the deploy isn't the cause".
- **The charts** (`.cv-mncharts`, grid `repeat(4, minmax(0, 1fr))`, gap 14; 2×2 under 1200px of the page's room,
  one column under 640px, both by the page's container): Requests, Errors, Slowest 5%, Memory, each a panel
  (`.cv-mnchart`). The head is the Label and "last 10 min" (`.cv-mnnow`, 12px mono fg-3; with script the hovered
  point's time); under it the value (`.cv-mnvalue`, 500 26px mono fg-1, `.cv-mnvalue-warn` while the latest
  10 minutes are unusual), its unit (`.cv-mnunit`, 13px fg-3) and "usually 120" at the right
  (`.cv-mnusually`, 12px fg-3). A chart with nothing to draw says why in one sentence in the plot's place
  (`.cv-mnchart-empty`, 13px fg-3, min 120px tall, with a ○ when Traefik can't be read).
- **The charts are the console's second SVG family.** The Logs histogram (page 7) was the first: an SVG whose
  shapes are elements with attributes and whose colours are classes, never a `style` attribute (the page's policy
  forbids it) and no script needed to draw. `<svg class="cv-mnsvg" viewBox="0 0 300 120" preserveAspectRatio="none"
  role="img" aria-labelledby=…>` inside `.cv-mnplot` (margin 14 16 0), 120px tall; every stroke is
  `vector-effect: non-scaling-stroke`, so the squeeze doesn't thicken it. Inside, in this order: three
  gridlines at 25, 50 and 75% (`.cv-mngrid`, 1px line-1); the **band** (`.cv-mnband`, a `<polygon>` from the
  lowest to the highest value of the same hour on each earlier day, ink-3 at 0.7: a band between two values,
  never an area from zero); the unusual stretch (`.cv-mnwarn`, a `<rect>` from its start to now, warn at 8%, on
  Errors and Slowest 5% only); gaps (`.cv-mngap`); the deploy markers (`.cv-mndeploy`, 1px dashed `<line>`s in
  rolling, `.cv-mndeploy-failed` for a failed deploy, each with a `<title>`); the series (`.cv-mnline`, a
  1.5px fg-1 `<polyline>`; on the host's chart a second `.cv-mnline-ref`, dashed, for what is reserved); the
  crosshair (`.cv-mncross`, hidden until script gives it `.cv-on`).
- **What the band means, and says.** The band is "the same hour over the last 7 days": its `<title>` names the
  days it rests on ("the same hour on the last 7 days: 3 to 9 req/s" or "…on the 3 days there are"), so a band
  built from 3 days never looks like a week. Before a full day of history there is no band and no "usually", and
  the caption (`.cv-mncap`, 11px/1.4 mono fg-3) says "Building the baseline: started 2026-10-25 UTC. The usual
  range appears after a full day." On the 7 d range the band thins to the left (older hours have fewer earlier
  days kept), said once, in one caption line under the chart grid (`.cv-mncap.cv-mnnote`): "The band thins to the
  left: older hours have fewer earlier days kept." The band's low and high edges are drawn over the polygon as
  1px line-2 polylines (`.cv-mnband-edge`), so a narrow band still shows. The polyline's `<title>` names the
  range's min, max and latest, and a visually hidden table carries the numbers.
- **The scale.** Each chart's top gridline (the one at 75% of the height) is labelled with its value
  (`.cv-mnscale`, 11px mono fg-3, a span over the plot's left end, above that line): "100 req/s", "5%", "150 ms",
  "3G". The scale is set so that line is a round number (1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8 times a power of ten) at
  least as high as the data needs, and the Errors chart's is never under 5%, so a calm chart doesn't zoom into its
  noise. The host's memory chart has one too. A head with no number is "—" alone, never "—%".
- **The head is the last 10 minutes.** Every chart's value is the last 10 minutes at every range (the window
  the unusual rules read; memory's median), labelled "last 10 min" (`.cv-mnnow`) where it used to say "now"; with
  script the hover replaces the label with the point's time, the value, and that point's own "usually".
  The value is in the warn hue only when a rule judged it.
- **Gaps are never zero.** A minute the sampler couldn't read writes no row, and the series breaks there: the
  polyline ends and starts again (several `<polyline>`s, or one with a break), and a long stretch is drawn as
  `.cv-mngap` (a faint ground with a dashed edge, the same language as the histogram's unread bins). A chart is
  never drawn down to zero for what wasn't measured.
- **Deploy markers and labels.** The markers are the Logs histogram's, in the same hue; their labels
  (`.cv-mnlabels`, a flex row at the plot's top right, over the plot; `.cv-mndeploy-label`, 11px mono rolling,
  with a 3px ink-1 halo so it reads over the line) say "`supplier-gw` v24": one label per marker, "and N
  more" when they crowd. Deploys within 5 minutes of each other (each of the one before) share one marker,
  labelled "10 deploys", whose `<title>` lists them. The HTTP charts mark only the deploys of apps with a domain;
  the Memory chart marks them all.
- **The axis** (`.cv-mnaxis`, 8 16 0, 11px mono): the start, the middle and "now", in UTC, **fg-3**. Text is never
  fg-4 (the rule in Colors).
- **The Meter** (the handoff's, here an SVG): `<svg class="cv-mnmeter-svg" viewBox="0 0 100 6"
  preserveAspectRatio="none">`, 6px tall, radius 1 (the svg clips), with `.cv-mntrack` (ink-3) full width, then
  `.cv-mnreserved` (what Nomad has set aside, **hatched**: a `<line>` whose dashed stroke draws vertical ticks, so
  no gradient and no pattern id), drawn **after** `.cv-mnfill` (fg-2, what is used), so the reservation still
  shows when use is above it (fg-4 ticks read on the track, the fg-2 fill and the warn fill). Lengths are attributes (`width`
  on the rect, `x2` on the line), so no `style` attribute is needed; a fixed set of width classes was the
  other choice and was rejected: a hundred classes for one number. Above 90% (an app's memory, the host's CPU) the fill is `.cv-mnfill-warn` **and**
  the readout takes `.cv-mnwarntext`, so the colour is never the only sign. The host's memory and each disk use the
  disk's thresholds instead: fg-2 below 85%, the warn fill and readout with a ◆ mark from 85%, a ■ mark from 95%
  (same warn hue; the mark tells the two apart). The hatched `.cv-mnreserved` line runs from 0 to the reserved
  fraction of the total (`x2`). Memory used is Nomad's host `Memory.Used`, which leaves out the
  page cache. The row (`.cv-mnmeter`) is a grid
  `40px minmax(0, 1fr) auto`: the label (`.cv-mnmeter-label`, a Label), the bar, the readout
  (`.cv-mnmeter-read`, 12px mono fg-2, "18/40G" for a disk). Memory and CPU read **split**, "1.7G used · 1.3G
  reserved of 1.9G" and "1.2 used · 0.8 reserved of 2 vCPU" (without a reservation, "1.7G used of 1.9G"); that is
  too long for the bar's row, so `.cv-mnmeter-split` puts it under the bar. **vCPU is the one CPU unit** on the
  page: the readout, the sparkline's title and figure, the room sentence ("(32 MB, 0.1 vCPU each)"); MHz only
  when the host's cores weren't read. The Running tab's `<meter>` (feature 016) stays: it is one
  thin bar with no reserved part; this one is for capacity, where used under reserved under total is the point.
- **The apps table** (`.cv-panel` with `.cv-mntable`, a container of its own, `cvmntbl`): a head 38px on ink-2
  (`.cv-mnthead`, Labels), rows 52px (`.cv-mnrow`), grid `14px minmax(0, 1.3fr) 110px 100px 150px 130px
  minmax(0, 1.2fr) 80px 36px` (CPU is 222px: its figure sits beside the line), gap 16, padding 0 18. A row: the
  mark is **the app's status first**, as the Apps home has it (■ not running or deploy failed, ○ stopped or never
  deployed, ◐ rolling out, ◆ some copies short, ● healthy); ◆ "unusual" is only what is left, a serving service
  whose numbers are unusual against its week (■ "failing" when the issue is failed). A service that serves
  nothing gets no "less traffic than usual" issue at all (its cause is on the needs-you list, and the row's ■ is
  enough); the quieter sentence has the deploy clause like the others. A place in which nothing serves says "Nothing
  is running in `Shop` / `staging`: `web` is stopped." with ○ in place of the calm line. The name (`.cv-mnname`: `.cv-mnname-text` 500 14px mono fg-1, "`hollo` / `web`" with several
  services; under it `.cv-mncopies`, 12px fg-3, "2 copies · no domain"); Requests, Errors, Slowest 5%
  (`.cv-mnnumber`, 13px mono, right-aligned; `.cv-mnnumber-warn` when unusual; "820 ms · usually 180" with
  `.cv-mnusual` for the quiet part; "—" is `.cv-mnnumber-none`, fg-3: no domain, no number); CPU (`.cv-mncpu`
  with the 120×24 `.cv-mnspark` and its `.cv-mnspark-line`, 1.25px fg-2, and the figure `.cv-mncpu-read` beside
  it, "0.4/0.5 vCPU", used over reserved); the CPU and Memory cells sit above the row link's overlay so their
  tooltips can be reached; Memory (`.cv-mnmem`: a meter of at most
  140px and the readout `.cv-mnmem-read`, 12px fg-3, warn above 90%); Restarts (`.cv-mnrestarts`, warn from 2, the
  rule's threshold); and the logs link (`.cv-mnlogs` in its own `role="cell"`, `.cv-mnlogscell`, so a row has as many
  cells as the head has headers; a 28px target, the `scroll-text` icon, `aria-label` "Logs of booking-api", to
  `/logs?app=<id>&service=<app>/<service>`). Rates and percents have one decimal ("96.0/s", "2.4%"). The row is one link to the app's Running tab: the name's link covers the row with `::after`
  (no nested anchors), and the logs link rides above it. Sorted by the sort bar: unusual first (by how far),
  most traffic, most memory.
- **The table folds under 980px of its own width**, not the contract's 640: nine columns and the CPU figure need
  about 950px (the fixed ones are 710px with the gaps), so a table folded at 640 would scroll sideways between 640
  and 950.
  Folded, the head goes; mark, name and copies are the first line; then Requests, Errors, Slowest 5% and CPU as
  label and value (the label is each cell's `data-label`, 5.5rem, like the Domains rows); the memory meter takes
  the width; Restarts and the logs link close the row. No cell scrolls: every track is `minmax(0, …)` and text
  breaks anywhere.
- **"This host"** (`id="host"`, `.cv-mnhost`: a panel, padding 18, gap 14): the meters for cpu, mem and disk
  (reserved hatched for cpu and mem; one disk row per watched filesystem when they differ, its mount in the
  readout), the room sentence (`.cv-mnroom`, 14px/1.5 fg-2; `.cv-mnroom-warn` in the warn hue for "No room…"; its
  `title` is "Nomad's count of what fits. Caravana's and the host's own processes aren't reserved."), and a 7-day
  memory chart under them (the chart shape without panel margins: used solid, reserved dashed, with a key,
  `.cv-mnkey`, whose second item is `.cv-mnkey-res`). The Apps home's **Platform panel** is the same panel
  (`.cv-mnplat`, an `<a>` to `/monitoring#host`, which only lifts its edge to line-2 on hover): a line "● 1 server up"
  (`.cv-mnhostline`, 14px fg-1, an 8px mark; ■ "Can't read the host's numbers" when the sampler failed), the memory and
  disk meters and the room sentence, under a "This host" Label and above Activity in the rail. Multi-server capacity
  is Phase 3.
- **The footer** (`.cv-mnfoot`, 13px fg-3): "Sampled every minute and kept for 8 days. Requests come from Traefik,
  memory and CPU from Nomad." and the line about long-lived connections.
- **Narrow:** the chart grid and the issue rows narrow by the page's room (the rules at the end of the
  Monitoring block: 2×2 under 1200px, one column and stacked actions under 640px); the filter row wraps and its
  spacer goes; the plot keeps its 120px and the axis its three times. On touch screens the logs link is 44px (the
  bars already are). Every track is `minmax(0, …)` and long words break anywhere, so nothing scrolls sideways at
  390px.

### The Operator view (feature 027, page 1)
The console has two views of one host. The **toggle** sits under the brand in the sidebar and, under 900px,
as the first row of the Menu panel: a `<nav aria-label="View">` of two plain links in a segmented control
(a 1px line-1 edge, ink-1 ground, two equal 30px cells; the current one is ink-3 with fg-1 and
`aria-current="page"`, the other transparent with fg-3). They navigate, so they are not radios. The mode is
the URL (`/ops` and below are Operator); the pages both views share draw the sidebar of the view last
visited, kept in a plain cookie. The **Operator sidebar** has two groups, Server (Overview, Server) and
Platform (Updates), in the item shape of the Developer one; Updates may carry a small mark after its name
(a count, a square or a diamond) in fg-2 mono, never fg-4. The Overview's **server panel** is a panel with a
16px padding and a 13px gap: the node's mark, its name in mono 500, the pool as a small outlined chip, the
copies' count at the right; then the spec line (mono, fg-3), the same meters as Monitoring's "This host"
with its split readouts ("1.5G used · 0.7G reserved of 1.9G"; there is no separate Capacity section on one
host: it would repeat these meters and the room sentence of the Server section), and the copies as chips grouped by app (a failed copy has the failed ground, a starting one a
dashed edge, a draining one a dashed edge and a line through its text; past 40 the rest is one sentence).
The **activity row** (Live activity) is three columns, a 64px time, a 92px kind word and the sentence with a
6px mark, in 12px mono fg-3 for the first two and 14px fg-2 for the sentence; under 420px of the panel's own
width (a container query) the time and the kind share one line above the sentence. The time is UTC (the
panel's note says "times in UTC") and the viewer's own time is in its title; a row that arrives live has the
5% veil once and nothing more. The sentence comes from the service as parts and is drawn by the console's
sentence template, so every name in it (program, app, service, schedule, version) is mono, wherever it
stands in the sentence, and an app outside Default › production is said in full as the table and the
needs-you rows say it, "Shop › staging › `web`": the place muted (fg-3, the environment mono), the name
mono (one function, `labelParts`, in the service; the console's `places.label` writes the same words); a
deploy that is rolling out has the rolling mark (◐), and ○ is for what stopped. The feed lists one row
per event: a failed deploy, schedule run, backup or restore is its own row, and the needs-you list adds a
row only for what has no record of its own (disk, unhealthy copies, restarts, out of memory, domains, OS
updates, no backup destination), plus a "Resolved:" row for every kind.

The **apps table** has seven columns (`minmax(140px, 1.3fr) 136px 80px 92px 64px minmax(140px, 1fr) 160px`):
State and Last change never wrap and the table folds under 920px of its own width, so nothing is cut. Folded,
a row is the name and the state on one line, and under it the five facts as **label-over-value cells** in
`repeat(auto-fill, minmax(9rem, 1fr))` (about 80px an app at 800px). Each cell has two items, its label
(from `data-label`) and one value element, so the label always sits over its whole value. State is the run
state, nothing more. **Unusual is a mark, not only a colour:** only when 025's `Judge` has an issue for the
app, a 7px ◆ warn mark leads the CPU line, the line is warn, and mark and line are one link to the app's row
on `/monitoring`, whose `aria-label` and `title` are 025's issue sentence and ", open monitoring" (more
than one issue adds "(and N more issues)"); with no issue the line is fg-2 and there is no mark and no link.
A **stopped app** shows its line as what it used while it ran, "—" beside it and the title "CPU while the
app ran; it is stopped now" (Monitoring's words, one constant), no memory and no "now" value anywhere.
The stats line's cpu and mem are the newest sample's, the one the meters show (one window, never a mean).
The meters' readouts all sit under their bars; the disk's reads "5.8G used of 18.3G · /".

The page has four sections in reading order: Needs you, Server and Apps, Live activity. Server and Apps are
**two live regions**, each swapped by its own part (`/parts/ops/server`, `/parts/ops/apps`) on the notices it
needs, so a refresh of one never replaces the other, and links keep a stable `id` across swaps (the table's
`ops-app-<app id>`, the chips' `ops-copy-<copy id>`, the unusual link's `ops-cpu-<app id>`) so htmx gives
keyboard focus back to the same link after a swap. Side by side (a container of 1200px or more) Server and
Apps are the left column and Needs you with Live activity under it the right; under that width it is one
column in that order, so Needs you is never under a long table. The Needs-you action cell (shared with the
Developer home) has a minimum width that fits "View deployment", the button at its right edge, so the times
line up from row to row.

### Updating caravana (feature 030)
The Updates page asks for caravana's own update in two steps, and neither runs anything: **Update to
0.17.0…** (a primary small link in the caravana row's notes) opens a **confirmation page** in the Stop
page's shape (the headline, one panel of plain sentences about what restarts, then the primary button
and Cancel), and its post only records a request that the server's root updater picks up. What the update
is doing is the **run panel**, a banner row (the domains banner's grid: a 9px mark, the sentence, the
explanation in fg-2, a mono meta line in fg-3, and Try again… in the action column after a failure) placed
between the needs-you banners and Available. While a run is open it asks for itself every 5 s and ignores
failed requests, since the console restarts during the update; without script the page has a 15 s
`noscript` refresh, only then. The panel says the outcome for 24 hours (● updated, ◆ rolled back,
refused or not finished, ■ failed), so the page never needs a banner of its own for the needs-you item.

### Servers (feature 031)
The **Servers list** (`/ops/servers`, the Operator sidebar's "Servers") is one panel with a row per server in the
grid `200px 120px repeat(3, minmax(0, 1fr)) 100px` (gap 24, padding 16/18): the name (mono 500 15px, fg-1) over its
spec line (mono 12px fg-3), the quiet small state pill, the **cpu, mem and disk meters** and the copies (mono 13px
fg-3, right aligned). The whole row is the name's link (a stretched `::after`, so a waiting row's Cancel form sits
above it); under 900px of room a row stacks. The head is the title, a mono 13px fg-3 line of sums ("3 servers · 6 GB ·
6 vCPU", or "3 in default, 1 in build · …") and the page's one primary button, Add server; under it one line of 14px
fg-2 with a 7px mark says what the cluster can survive (healthy "survives the loss of one server", rolling while the
other two start to run the scheduler, idle at two servers, warning when a scheduler server is down) and says nothing
for one server.

**Role marks are facts, not statuses.** Under a server's name, `console` (Caravana runs here), `ingress` (public
traffic enters here) and `scheduler` (runs Nomad's scheduler) are small mono words, 11px fg-3 in a 1px line-2 box
with a 2px radius (`cv-slrole`). They carry no colour and no mark, since they say what a server is, never how it is,
and so they never sort or count as a state. The state is the pill: `ready` healthy, `down` failed, `not taking work`
idle, `disk filling` warning, `joining` rolling, `waiting` idle. A server with no numbers yet has a dash in each meter,
never an empty meter or a zero; a server that is down keeps its last numbers grey (fg-3 readouts, no fill) and reads
`0 copies`. The list's meter is the server page's at the list's size: a 36px label, the track with used solid and
reserved hatched, and the readout at the right ("0.5 / 1.9 GB"), with the warning mark and words above 85 %.

**Add a server** has two states in one layout (the command and the form at the left, a 400px **Checks** panel at the
right, one column under 900px). Before, the form (Name and Pool, hints in fg-3) and the checks idle with "Make the
command to start."; after, the command in a `cv-cmd` block (ink-0, 1px line-2, mono 13px/22px, broken after the pipe
with each option on its own line indented two spaces, joined by backslashes so it still runs) with a Copy button the
script reveals, the name and pool as facts and the checks live. **The token is shown once**, in the answer of the post
(`no-store`): the join's own page says the command was shown once, and no other page, part or redirect has it. The
Checks panel is four 14px lines with 8px marks: done is healthy and fg-1, the one being worked on rolling and fg-2,
the ones after it idle and fg-3. It asks for itself every 5 s only while a check is open (the panel carries the
`hx-trigger`, so a finished join stops asking), and without script the page reloads every 10 s with a `noscript` meta
refresh of the join's address. When all four pass, a rule, a sentence and the primary small button "Go to <name>".
Removing a server is a confirmation page in the Stop page's shape; a server that runs is never offered it.
Under the server page's facts panel one line in the `cv-srvreadon` shape leads to **SSH and open ports** (feature 069): "SSH and open ports are read by this server's agent every 5 minutes." with the link, or, on a server Caravana doesn't manage, the same words with no link.

**Labels, and moving work off a server (feature 042).** A server's labels are the same small chips (`cv-slrole`, so no
colour and no mark: a label says what a server is) under its name in the list and in the Labels row of the server
page's facts panel. The row holds the chips and one form of one text input ("ssd=true, region=eu", a word with no "="
is "=true") with a small secondary Save; the form is kept across the body's refresh (`hx-preserve`) so what is being
typed stays, and its error and the quiet note "Nomad hasn't taken them yet" sit outside it. The head's actions are small
secondary buttons: **Move work off…** (a link to the confirmation page) for a server that takes work, **Accept work
again** (a post) for a ready one that doesn't, and neither while a move goes. The state pill says `moving work off`
(rolling) while one goes. The **move panel** is the body's first panel while a move goes and after it (an hour after it
ended on a server that takes work again, then it is history): a 15px fg-1 line with the 8px mark ("Moving work off · 3
of 5 moved · until 14:30 UTC", "Moved 5 copies in 2 minutes", warning "The move didn't finish · 3 of 5 moved", idle "The
move was cancelled"), the one button at its right (Cancel while it goes, Accept work again after), what stays as mono
names with their reasons in fg-3, and a 13px fg-3 note that the server takes no new work. The confirmation page is the
removal page's shape: what moves, what stays and why, the note about a service with one copy, a deadline select (5, 15,
30 or 60 minutes, 15 selected) and the primary button.

**Placement on Configure.** Each service's Placement panel says its rules as sentences in fg-1, names in mono ("Only on
servers with `ssd=true`", "Prefers `region=eu` (weight 80)", "Never on `three`", or "Any server that accepts work."),
under the service's own form and posting by itself with the page's revision (a deploy). Its three inputs are Require and
Prefer (mono text, hints in fg-3) and Never on (one checkbox per managed server, and a name that is no server any more
stays listed and checked, with "(not a server any more)", so saving never drops it). An app that keeps its Compose file
shows the sentences and "Set through the API, in the Compose settings.", with no form.

### SSH and open ports (feature 069)
A read-only page per server, `/ops/servers/{name}/ssh-and-ports`: what on the server is open to the internet, and who
logs in over SSH. It is its own page, not a section of the server page (the server page is long, and "Security" already
names Operator › Security, the image scanner, so nothing here is titled Security). The title is "hel-1 · SSH and open
ports", the back link `← hel-1` (`cv-srvback`) goes to the server page, and the sidebar's current item stays Servers.
The head is Updates': the h1, a `cv-lede` ("What on `hel-1` is open to the internet, and who logs in over SSH.
Caravana's agent reads it every 5 minutes; nothing here changes the server.") and one 13px fg-3 line, "Last read 3 min
ago.", with the exact UTC time in its title and the viewer's own added by `ops.js`. Four sections follow, each a `cv-label`
h2 over a `cv-panel`, with the anchors `#ports`, `#ssh`, `#fail2ban` and `#logins` (`scroll-margin-top: calc(52px +
12px)`, so the two needs-you actions land under the top bar): Open ports, SSH, Fail2ban, Logins over SSH.

**Nothing on it changes anything.** No form, no post, no primary button. The only controls are the native `<details>`
of a jail's banned addresses and the Copy button the script reveals beside each `cv-cmd` command (the Updates pattern).
The words are the designer's and are written once, in `internal/ui/opsssh.go`. Every text is fg-3 or brighter.

**The tables** are Table and rows: grid rows in the panel, a 36px Raised Control head in Label style, mono facts (`cv-ssh…`,
each panel its own container `cvssh`). Under 640px of the panel's own width a row stacks: the first cell (the port, the
jail, the time) alone on the first line, the others label over value in two columns (the cell's `data-label`), the wide ones
(Listens on, What it is, From) across. Open ports has Port (`5432/tcp`), Listens on (one address per line, `[::]` for the IPv6
wildcard, `overflow-wrap: anywhere`), Program (`—` in fg-3 when unknown), What it is and Firewall. A socket is one row per
port and protocol. **What it is** says whose the port is: "SSH", "Caravana: web traffic", "Caravana: network between
servers", "Caravana: Nomad", "Caravana: console", "Published by <place label>/`service`" (e.g. "Published by Shop › staging › `db`/`postgres`"; the place muted, never the app's
ID), "Docker, outside Caravana" and "Not Caravana's or an app's"; Traefik is never named. **Firewall** says "lets it in",
"blocks it", "goes around it" (a Nomad- or Docker-published port) or "off". A published database port (container port 5432,
3306, 6379 or 27017) has a second line in the deploy note's manner, fg-2 with no mark: "Anyone can reach this database and try
its password." **Only a row that needs the owner has the 7px ◆ warning mark** before its port, with "needs you: " for screen
readers; when a table has one, every port leaves room for it so the ports line up. Order: the rows that need the owner, the
ports apps publish, SSH and Caravana's own, then the ports the firewall blocks, each by port number. Under the table, one
`cv-note` for each kind of row that exists (a published port goes around the firewall; Docker's do too) and always the note
that open means a public address with the firewall letting it in, and that a hosting provider's firewall isn't seen. A firewall
that is off is the panel's first line, with the warning mark.

**SSH** is the Space section's rows (`cv-spacerows`): the label in fg-1, the value, sshd's own setting as the note in mono fg-3.
The value is a word, so it is sans (`cv-spaceval-sans`; a number, the tries and the ports, stays mono), and the note is mono
(`cv-spacenote-mono`). "Password login: on" has the ◆ mark; root login, key login, tries and ports never do. Under the
rows one `cv-note` says that settings inside a `Match` block aren't seen (`sshd -T` runs without connection parameters).
When password login is on the panel ends with the fix as a sentence (which settings to turn off, in which file, and to check a second terminal
first) and a `cv-cmd` with Copy. **Fail2ban** starts with its state line and an 8px mark (healthy when it runs with jails,
warning with none or when it isn't running, idle when it isn't installed), then the command that fixes the state, then the jails
table with `sshd` first; a jail with bans has a closed `<details>` under its row with the console's chevron, "Banned addresses · 3",
and the addresses as a wrapping mono list (at most 50, then "and 12 more" in sans); one with none says "No address is banned."
**Logins** are the newest ten accepted over seven days, the time with the clock partial and the viewer's own time on its own
line, then, under a `cv-spacesub` label, "Failed in the last 24 hours": the count and the addresses that tried most, mono over a
sans fg-3 "attempts".

**A section the agent couldn't read** draws only "The agent couldn't read Fail2ban on its last reading." with the idle mark; the
others draw normally. **A server with no reading** (not managed, an older agent, no first reading yet) says so in one line in
place of SSH, Fail2ban and Logins; the ports apps publish on it are still listed, since the console knows them from Nomad. **A
server that hasn't reported for 15 minutes** keeps its sections under a `cv-notice` with the warning mark ("No report from the
agent on `hel-1` for 42 minutes. What follows is its last reading.") and keeps the "Last read" line. The page draws no banner:
its ◆ rows carry the two needs-you items, which the server page draws as banners.

### Links that leave the console
**The Leaving-Is-Marked Rule** (task 4t2d). A link whose target is outside the console (an app's
address, a CI run, an advisory, a release on GitHub, the guide, a template's upstream) opens in a
new tab and says so: the external-link icon at 12px, 3px after the text, in fg-3 like an underline,
on the text's baseline, and " (opens in a new tab)" for screen readers. The icon never starts a line
alone: it sits in one unwrapping span with the text's last word, or with a host's last few
characters, so a long mono host still wraps before it. Where a column clips (the Apps home's
addresses, `cv-ext-clip`) the cut falls inside the host and meets its end with no gap:
`pr-13.bl….com↗`. A row offers one way out to a place: Previews' address is plain text beside its
Open button. Every such link is drawn by the `ext` partial,
`{{template "ext" (ext .URL .Host "cv-domain")}}`, with `rel="noopener noreferrer"`, and a test fails
on one drawn any other way. A link that is only an
icon (the Domains row's open icon) or a button that already wears the icon (Previews' Open) keeps
its shape and says "opens in a new tab" in its label. Links inside the console open in place.

### Live updates
Regions that change (the apps table, copies, history, activity) refresh in place from the page's
event stream; what is being typed, such as the deploy form, sits outside every live region. Motion is
the live disc's single ping when the stream opens, the 120ms hover and focus transitions and the
button press. The theme also defines a 700ms tick flash and a 180ms drop-in, but no 007 surface
applies them yet. Reduced-motion settings turn all of it off: the stylesheet ends with a
`prefers-reduced-motion: reduce` rule that removes every animation and transition.

**The One Tick Rule.** Motion only answers an event, and only once. No looping animation, no
pulsing, no skeleton shimmer. A spinner only where a real wait is happening.

## Do's and Don'ts

### Do:
- **Do** pair every status color with its mark (● ◐ ◆ ■ ○).
- **Do** set every name, version, id, number and time in IBM Plex Mono with tabular figures.
- **Do** open every overview with the headline sentence (30px, weight 400), with raw data in mono
  underneath.
- **Do** build depth only from the four ink steps and the hairlines. Hover moves a surface one
  step further from the panel (up in dark, down in light).
- **Do** keep the main action neutral: a Readout White fill (Readout Ink in light), at most one per view.
- **Do** sort lists failed → warning → rolling → healthy → idle.
- **Do** explain a problem in a sentence plus one fix button, and put the raw Nomad error under it in
  muted mono.
- **Do** give a view's content at most one primary button, and put it in the form it submits; the
  frame's New app and an app header's Deploy link are the only others.
- **Do** confirm a consequence in a `<details>` disclosure under its button, and make Delete app ask
  for the app's name.
- **Do** label stacked-row facts with their column's name (`data-label`) and give every standalone
  link and control a 44px target on touch screens.
- **Do** tag a stderr line with the word "stderr" and keep stdout lines unmarked; set a log line as
  text, never markup.
- **Do** put every command to copy in its own `cv-cmd` block, and every error under its field with
  the field autofocused.
- **Do** set every piece of text in fg-3 or brighter. fg-4 draws marks only (the No-Dim-Text Rule).
- **Do** take every color from the theme tokens, each with its dark and its light value. If a color is
  missing, add a token instead of writing a raw oklch value in a component (the Token-Only Color Rule).
- **Do** draw every link out of the console with the `ext` partial: a new tab and the external-link icon (the Leaving-Is-Marked Rule).
- **Do** check a new surface in both themes, by the system's choice and forced from Settings › This browser.

### Don't:
- **Don't** use the status hues for decoration, links, tabs or the main action.
- **Don't** show status as a colored dot or color alone, and don't rely on telling red from green.
- **Don't** add drop shadows to panels, cards, buttons or inputs. Shadows are for overlays only.
- **Don't** use gradients, texture, imagery or illustration. The rolling mark's half fill is the only pattern.
- **Don't** add a colored left-border accent to panels, rows, banners or log lines, or a status colour to a panel that isn't a status (the Delete app panel has none).
- **Don't** round anything fully except the circular status marks and the live indicator's disc
  and ring.
- **Don't** use daisyUI's solid `alert-*` fills for problems. Use a panel with a mark, a sentence
  and an action.
- **Don't** loop any animation, including the live dot.
- **Don't** put a label above a page headline or a panel title. The mono label is a section's own
  heading, never a kicker.
- **Don't** use emoji or unicode glyphs as icons. The only glyphs are → in diffs and · as a
  separator. Icons are Lucide line icons, and only in buttons, toolbars and the sidebar.
- **Don't** recolor the logo mark, give it a gradient or a shadow, rotate or re-order its pieces, swap a
  piece for another shape, or set the wordmark in another typeface (it is "caravana" in Plex Mono 600). See
  "Logo" in Components.
- **Don't** run a command into a sentence, or let a long one break at a hyphen mid-line.
- **Don't** show a status glyph from a font (● ◐ ◆ ■ ○). Draw the mark in CSS.
- **Don't** make it look like Dokploy, a gradient "AI dashboard", or a Grafana wall of charts.
