# Design: Mail-Tools

Mail-Tools is a **tool of the system**: light **paper** on **mist**, **ink** for the one main button, and the build of a program that is part of
the computer, with small corners, fine edges, compact rows and one dark **fir green** for what runs or is chosen. It shares type and palette with
the program Transcribe. The values are the variables at the top of `packages/ui/public/style.css`, nowhere else. The structure
(one sidebar, a page for each task) began in `docs/plan/overhaul-plan.md` and is described in the `docs/program.md` („Interface“), the review behind this direction in `docs/design-review.md`.

## Principles

- **The folders carry the colour.** The interface itself is neutral, so that the colour of a target folder is seen at once. Colour and icon
  belong to the folder (`folders.json` of the rules), and its name always stands beside them.
- **How many went where is a bar in these colours**, by area (the top folder, whose colour its subfolders share): one bar for one amount (`.anteile`), stacked bars for
  days (`diagramm.js`). The list of names and numbers beside it is the legend and takes part: pointing at or pressing an area picks it out.
- **The inbox is one bar on its way** (`inboxBalken` in `bausteine.js`), the same one from the first look of the assistant through ticks and preview to the mails moved, and
  under „Neu sortieren“: grey stays in the inbox, pale would go to a folder, full colour has gone there. It never jumps to a new state but moves there, and it only shows what the
  server counted. Beside it stand the numbers in words.
- **One filled button.** A page has at most one, in ink: the step most people take next. It moves with the state: under „Neu sortieren“ from
  „Vergleich ansehen“ to „… Mails auf dem Server verschieben“, on „Postfächer“ from „Jetzt synchronisieren“ to the open form of a new mailbox. Dialogs lie over the page and count for themselves.
- **A sheet for each thing.** What belongs together lies on one sheet, its parts divided by hairlines. No sheet on a sheet, and no sheet
  for each of several parts that fold out.
- **State is never colour alone.** A word or an icon always comes with it.
- **Quiet until needed.** An action that repeats in every row stays quiet; weight and colour are for what differs.

## Colours

| Variable | Meaning |
| --- | --- |
| `--bg`, `--leiste`, `--card`, `--feld` | mist behind, a step darker for the sidebar, paper for the sheets, white for what one writes in |
| `--text`, `--muted` | ink; quieter text, at least 4.5:1 on paper and on mist |
| `--accent` | the one filled button: ink with paper text |
| `--aktiv`, `--on-aktiv` | fir green (`--tanne`): runs, is on, is chosen. Progress, switch, the icon of where one is. Never for a button that is merely important |
| `--gewaehlt` | the tint behind the mail that is open in the search |
| `--mark` | the words found: the yellow of a real marker |
| `--rand`, `--line` | edges of buttons and fields (3:1); hairlines around sheets and between rows |
| `--weich`, `--auswahl`, `--spur` | soft ground, hover on it, the track of a progress bar |
| `--balken` | the tip in the chart, the one floating part in ink |
| `--ok`, `--warn`, `--danger` and `…-weich` | states as text, and the tint behind them |
| `--fokus` | the focus ring, 2 px with 2 px distance |
| `--f-…` | target folders |

The fir green has the hue of the mist (158), so it belongs to the ground instead of standing against it. Dark follows Windows
(`prefers-color-scheme`): there the main button turns over (paper with ink text) and the green becomes light with ink on it. The icons of the program and of the notification area
(`internal/desktop/symbol.go`) are an ink tile with a paper envelope; while a job runs they get a dot in the light green,
while an agent waits for an answer a larger one in amber.

## Type

Atkinson Hyperlegible Next, made for legibility and delivered with the program (`packages/ui/public/schrift`, licence OFL.txt beside it);
the Mono only for paths and logs. Nothing is loaded from the internet.

Five sizes, each with one job: `--t-titel` 24 px page title, `--t-abschnitt` 17 px section and dialog, `--t-text` 15 px text and buttons,
`--t-neben` 14 px beside it, `--t-klein` 13 px for the chart, table heads and tags. Nothing is smaller; the subject of an open mail
alone stands between them at 19 px. Weight 400 is the rule, 500 for
buttons and labels, 600 for headings, names and where one is; 700 is not used. No capitals as a heading, no letter-spacing on buttons.

## Shapes and parts

- Four corners: `--r-marke` 4 px (tags), `--r-knopf` 6 px (what one presses or writes in), `--r-blatt` 8 px (sheets), `--r-schwebend` 10 px
  (menus, dialogs, floating bars). What lies inside another has the smaller step. Round are only avatars and dots;
  the switch alone is a pill.
- Buttons are 32 px high (`--h`), the height of Windows' own: filled (`.primaer`), with a fine edge (no class), quiet (`.leise`). Within a
  sentence `.leise` is an underlined link. On hover there is only a tint: filled it would be a second main button.
- Where one is in the sidebar, or which of several is chosen: a tint of fir with the icon in fir and weight 600.
- Rarer actions are in the „⋯“ menu (`mehrMenue`), deleting always there. In the agents' log taking back is the one action of a row and a quiet button.
- What takes effect at once is a **switch** (`.schalter` with `role="switch"`), what waits for a button is a checkbox.
- Lists look like a mailbox: letter avatar, sender, subject, folder.
- What lies still has a hairline and no shadow. A shadow means that something floats: menus, dialogs, the bars for a dry run and for
  chosen mails, which are paper too.
- On touch screens click targets are 44 px (one block at the end of `style.css`), links within sentences aside.
- The keyboard focus never falls to the top of the page: whoever redraws, hides or disables what was pressed calls `fokusRetten`
  (`gemeinsam.js`). A bar that floats has its `scroll-padding`, so that it covers nothing that has the focus.
- What comes before the ordinary pages (the move, the assistant) stands alone: no sidebar, one step at a time, its title says what was found.
- Every job shows the same progress block (`.fortschritt`): title read aloud, bar, „Abbrechen“, time. A job that moves mails fills the bar of the inbox (`laufBalken`).
- Motion is short, shows a change and stops with `prefers-reduced-motion`: a row that is dealt with folds up (240 ms), a bar goes to its new parts (500 ms). Nothing moves
  just to be looked at. The one exception is the opening film.

## The opening film

Whoever starts Mail-Tools for the first time sees a film of 15 seconds before the first page (`auftakt.js`, `auftaktfilm.js`): letters fall, more and more of them, until
everything stops; one of them begins to glow; the light goes on, all others fly into the shelf, the one stays in front; a blank sheet rises and becomes the first form.
It is **too much, then quiet, and what counts is still there**. It is the only place where Mail-Tools wants to move somebody, and that works once: in everyday use the
interface stays still. What it has to keep to:

- It plays once, before everything else, and never again by itself; „Auftakt noch einmal ansehen“ stands beside the version under „Programm“. Whoever has accounts never gets it.
- It is never in the way: „Überspringen“ from the first picture on, Esc and Enter, and the page loads behind it meanwhile. If the first picture takes more than two
  seconds, or the computer has no 3D or draws too slowly, the first form comes at once; no pictures stand in for it.
- With `prefers-reduced-motion` only the closing picture is shown, for a moment.
- It ends without a cut: the sheet has the place, size and colour of the form it becomes, also in the dark design, where it gets evening on the way.
- No sound, no video, no library. Its letters are those of the product page, all of them invented, with one stage for both (`site/js`).
- Its colours belong to its light, from night to morning. They stand in `auftaktfilm.js` and at the top of `auftakt.css`, not in `style.css`.

## Do not

- Pills (fully rounded buttons, tabs, bars) and ink outlines of 2 px and more.
- A bright signal green, a second accent colour, colour gradients, a stripe at the edge of a card.
- Rows of underlined links as actions.
- Colour values, radii or type sizes outside the variables at the top of `style.css`.
