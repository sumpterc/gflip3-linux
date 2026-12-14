# D · Console+ — gflip3 UI mockups

Static HTML mockups of variant D for the Go Flip 3 (240×320 inner panel, 128×128 lid), shown at 2× in a 1440×900 frame.
Open `index.html`. No build step.

| File | Screen |
|---|---|
| `d-home.html` | Home + lid: block clock, status lines, last run |
| `d-apps.html` | App list: numbered rows with 1-bit glyphs |
| `d-settings.html` | Settings top level (menu list) |
| `d-settings-usb.html` | Settings › USB share: readout + quick actions |
| `d-run.html` | Run: saved commands, output pane, T9 command line |
| `styles.css` | Shared frame + console theme (`.t-console.t-d`) |

The console screens are a 30×20 grid in Menlo at 0.8rem (≈ 8×16 cells) with 4 px side margins, matching what fbcon draws with the kernel's 8×16 font.
Implemented by `gf3-shell` (go/applets/shell); the lid panel is 128×128 (16 cols × 8 rows).
