# Design review: Mail-Tools and Transcribe as apps of the system

December 2026. The question was: both programs look like the website from which they
have their type and palette, but they are programs on somebody's computer. How do they become more grown-up, with fewer pills and better weighted type? The bright green may go. The result is
described in [`DESIGN.md`](../DESIGN.md).

## What the review found

| Finding | Why it mattered | What changed |
| --- | --- | --- |
| Everything one presses was a pill with an outline of 2 to 4 px | Buttons, tabs, filters, chips and bars all had the loudest shape there is, so none stood out | 6 px corners and a 1 px edge; the pill remains for the switch, by which one knows it |
| Nearly every text was weight 600 or 700 | Where all is bold, weight tells nothing: names, buttons, navigation and numbers competed | 400 is the rule, 500 or 600 for what leads; 700 only for the capitals of speaker names |
| Large steps in size (32 px titles over 16 px rows) | The titles of a website, on pages one opens many times a day | Title 24 px (Transcribe 26), section 17 (19) |
| The bright green stood for running, on, chosen, today, all well, found words and the main button on ink | One signal with seven meanings is none, and it could not carry text on paper (1.5:1) | A dark fir green only for "runs, is on, is chosen"; found words get the yellow of a marker; the next step is always ink |
| Wide, soft shadows under everything | What lies still looked as if it floated | A hairline around sheets; a shadow only for what floats |
| Floating bars and menus in ink | The darkest surface of the page belonged to a rare action | Paper with an edge; ink stays with the one main button, Transcribe's word bar, timeline tip and recording bar |
| Mail-Tools: a cloud of folder pills on the overview, three separate cards for three parts that fold out, the same grey button in each row | Much frame, little content | Folders as a quiet list, one sheet with hairlines, buttons without a ground |
| Mail-Tools: the icon in the notification area was still the old blue one, the green dot in the browser icon meant nothing | The program did not look like itself outside its window | Ink tile with a paper envelope; a green dot only while a job runs |

What stayed on purpose: type and palette, one filled button per page, colours of folders and speakers, Transcribe's 16 px text
and 44 px click targets (its users are often older volunteers), the red pencil and the other marks in its editor.

Mail-Tools and Transcribe differ in density: Mail-Tools uses the 32 px height of Windows' own controls for long lists of mails,
Transcribe stays larger.
