// @scope.file app.theme
// @hash sha256:4dcb782a392be18d
// @implements spec.desktop_ui sha256:3041bbdcf0b5a494
// @ref default github.com/egoist/mygo/ui@1.0.0-beta.13
// @ref default config.store sha256:b49642aa028d360a
// @ref default kopia.types sha256:06dd81559d688041
// Light/Dark color palettes, DPI-adaptive zoom calculation, and shared reactive UI card/pill helpers.

package app

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mygopia/internal/config"
	"mygopia/internal/kopia"
	"mygopia/locales"
)

const (
	// windowBarMid is the vertical centerline (in window DIPs) shared by macOS
	// traffic lights, the sidebar header title, and the main toolbar.
	windowBarMid    = 22
	windowHeaderDIP = 2 * windowBarMid // 44 window DIPs
)

// topBarHeight returns the unified header row height in content DIPs so that
// both sidebar title ("Mygopia") and main toolbar stay pixel-centered on the
// native window controls (macOS traffic lights / Windows & Linux caption buttons)
// across all UI scale & zoom levels.
func topBarHeight() float32 {
	c := ui.Current()
	bar := c.TitleBar().Get()
	z := c.Zoom()
	if z <= 0 {
		z = 1
	}
	if bar.Height > 0 || bar.Left > 0 || bar.Right > 0 {
		return max(float32(34), float32(windowHeaderDIP)/z)
	}
	return float32(windowHeaderDIP)
}

// ComputeEffectiveZoom combines display-resolution adaptation, OS accessibility
// text scale, and the user's Small / Medium / Large preference (default Medium).
func ComputeEffectiveZoom(uiScale string, displayDIPWidth, displayDIPHeight int, osTextScale float32) float32 {
	var base float64 = 1.0
	if displayDIPWidth > 0 && displayDIPHeight > 0 {
		switch {
		case displayDIPWidth <= 1366 || displayDIPHeight <= 800:
			base = 0.94
		case displayDIPWidth >= 3000:
			base = 1.15
		case displayDIPWidth >= 2200:
			base = 1.06
		}
	}

	var preset float64 = 1.0
	switch uiScale {
	case config.ScaleSmall:
		preset = 0.90
	case config.ScaleLarge:
		preset = 1.12
	default:
		preset = 1.00
	}

	textMult := 1.0
	if osTextScale > 0 && !math.IsNaN(float64(osTextScale)) {
		textMult = float64(osTextScale)
	}

	z := base * preset * textMult
	z = min(max(z, 0.75), 2.0)
	return float32(math.Round(z*100) / 100)
}

// palette provides semantic surface tokens on top of ui.Theme for calm visual hierarchy.
type palette struct {
	canvas      style.Color
	sidebarBg   style.Color
	cardBg      style.Color
	subtleBg    style.Color
	border      style.Color
	borderSoft  style.Color
	text        style.Color
	muted       style.Color
	accent      style.Color
	accentSoft  style.Color
	successSoft style.Color
	warningSoft style.Color
	dangerSoft  style.Color
}

// AccentOption defines a selectable theme accent preset across Light & Dark modes.
type AccentOption struct {
	Key          string
	Label        func() string
	LightAccent  style.Color
	LightHover   style.Color
	LightPressed style.Color
	DarkAccent   style.Color
	DarkHover    style.Color
	DarkPressed  style.Color
}

var accentOptions = []AccentOption{
	{
		Key:          config.AccentBlue,
		Label:        locales.ColorBlue,
		LightAccent:  style.Hex("#2563eb"),
		LightHover:   style.Hex("#1d4ed8"),
		LightPressed: style.Hex("#1e40af"),
		DarkAccent:   style.Hex("#3b82f6"),
		DarkHover:    style.Hex("#60a5fa"),
		DarkPressed:  style.Hex("#2563eb"),
	},
	{
		Key:          config.AccentIndigo,
		Label:        locales.ColorIndigo,
		LightAccent:  style.Hex("#4f46e5"),
		LightHover:   style.Hex("#4338ca"),
		LightPressed: style.Hex("#3730a3"),
		DarkAccent:   style.Hex("#6366f1"),
		DarkHover:    style.Hex("#818cf8"),
		DarkPressed:  style.Hex("#4f46e5"),
	},
	{
		Key:          config.AccentViolet,
		Label:        locales.ColorViolet,
		LightAccent:  style.Hex("#7c3aed"),
		LightHover:   style.Hex("#6d28d9"),
		LightPressed: style.Hex("#5b21b6"),
		DarkAccent:   style.Hex("#8b5cf6"),
		DarkHover:    style.Hex("#a78bfa"),
		DarkPressed:  style.Hex("#7c3aed"),
	},
	{
		Key:          config.AccentTeal,
		Label:        locales.ColorTeal,
		LightAccent:  style.Hex("#0d9488"),
		LightHover:   style.Hex("#0f766e"),
		LightPressed: style.Hex("#115e59"),
		DarkAccent:   style.Hex("#14b8a6"),
		DarkHover:    style.Hex("#2dd4bf"),
		DarkPressed:  style.Hex("#0d9488"),
	},
	{
		Key:          config.AccentEmerald,
		Label:        locales.ColorGreen,
		LightAccent:  style.Hex("#16a34a"),
		LightHover:   style.Hex("#15803d"),
		LightPressed: style.Hex("#166534"),
		DarkAccent:   style.Hex("#10b981"),
		DarkHover:    style.Hex("#34d399"),
		DarkPressed:  style.Hex("#059669"),
	},
	{
		Key:          config.AccentOrange,
		Label:        locales.ColorOrange,
		LightAccent:  style.Hex("#ea580c"),
		LightHover:   style.Hex("#c2410c"),
		LightPressed: style.Hex("#9a3412"),
		DarkAccent:   style.Hex("#f97316"),
		DarkHover:    style.Hex("#fb923c"),
		DarkPressed:  style.Hex("#ea580c"),
	},
	{
		Key:          config.AccentRose,
		Label:        locales.ColorRose,
		LightAccent:  style.Hex("#e11d48"),
		LightHover:   style.Hex("#be123c"),
		LightPressed: style.Hex("#9f1239"),
		DarkAccent:   style.Hex("#f43f5e"),
		DarkHover:    style.Hex("#fb7185"),
		DarkPressed:  style.Hex("#e11d48"),
	},
}

func resolveAccentOption(key string) AccentOption {
	for _, opt := range accentOptions {
		if opt.Key == key {
			return opt
		}
	}
	return accentOptions[0]
}

// buildAppTheme constructs a calm, restrained Light or Dark ui.Theme with the chosen accent color.
func buildAppTheme(dark bool, accentKey string) *ui.Theme {
	acc := resolveAccentOption(accentKey)
	if dark {
		t := ui.DarkTheme()
		t.Dark = true
		t.Background = style.Hex("#141416")
		t.Surface = style.Hex("#1d1d20")
		t.SurfaceHover = style.Hex("#26262a")
		t.SurfacePressed = style.Hex("#2e2e33")
		t.Border = style.RGBA(255, 255, 255, 0.09)
		t.Text = style.Hex("#ededef")
		t.TextMuted = style.Hex("#8e8e96")
		t.Accent = acc.DarkAccent
		t.AccentHover = acc.DarkHover
		t.AccentPressed = acc.DarkPressed
		t.AccentText = style.Hex("#ffffff")
		t.Selection = style.RGBA(acc.DarkAccent.R, acc.DarkAccent.G, acc.DarkAccent.B, 0.38)
		t.Focus = style.RGBA(acc.DarkHover.R, acc.DarkHover.G, acc.DarkHover.B, 0.58)
		t.Success = style.Hex("#22c55e")
		t.Warning = style.Hex("#f59e0b")
		t.Danger = style.Hex("#ef4444")
		t.Radius = 7
		t.Spacing = 4
		t.FontSize = 13
		return t
	}
	t := ui.LightTheme()
	t.Dark = false
	t.Background = style.Hex("#f7f7f5")
	t.Surface = style.Hex("#eeeeeb")
	t.SurfaceHover = style.Hex("#e5e5e1")
	t.SurfacePressed = style.Hex("#dcdcd7")
	t.Border = style.RGBA(24, 24, 27, 0.10)
	t.Text = style.Hex("#18181b")
	t.TextMuted = style.Hex("#6e6e77")
	t.Accent = acc.LightAccent
	t.AccentHover = acc.LightHover
	t.AccentPressed = acc.LightPressed
	t.AccentText = style.Hex("#ffffff")
	t.Selection = style.RGBA(acc.LightAccent.R, acc.LightAccent.G, acc.LightAccent.B, 0.24)
	t.Focus = style.RGBA(acc.LightAccent.R, acc.LightAccent.G, acc.LightAccent.B, 0.52)
	t.Success = style.Hex("#16a34a")
	t.Warning = style.Hex("#d97706")
	t.Danger = style.Hex("#dc2626")
	t.Radius = 7
	t.Spacing = 4
	t.FontSize = 13
	return t
}

var appPalette = palette{
	canvas:      style.LightDark(style.Hex("#f7f7f5"), style.Hex("#141416")),
	sidebarBg:   style.LightDark(style.Hex("#f1f1ee"), style.Hex("#18181b")),
	cardBg:      style.LightDark(style.Hex("#ffffff"), style.Hex("#1b1b1f")),
	subtleBg:    style.LightDark(style.Hex("#f2f2ef"), style.Hex("#222227")),
	border:      style.LightDark(style.RGBA(24, 24, 27, 0.09), style.RGBA(255, 255, 255, 0.09)),
	borderSoft:  style.LightDark(style.RGBA(24, 24, 27, 0.05), style.RGBA(255, 255, 255, 0.05)),
	text:        style.Palette.Text,
	muted:       style.Palette.TextMuted,
	accent:      style.Palette.Accent,
	accentSoft:  style.Palette.Accent.Alpha(0.14),
	successSoft: style.LightDark(style.RGBA(22, 163, 74, 0.11), style.RGBA(34, 197, 94, 0.15)),
	warningSoft: style.LightDark(style.RGBA(217, 119, 6, 0.12), style.RGBA(245, 158, 11, 0.16)),
	dangerSoft:  style.LightDark(style.RGBA(220, 38, 38, 0.11), style.RGBA(239, 68, 68, 0.16)),
}

func paletteOf() palette {
	return appPalette
}

// card renders a calm bordered surface container.
func card(fn func()) ui.Element {
	p := paletteOf()
	return ui.Column().
		Style(style.Padding(16), style.Gap(12), style.Radius(9), style.Background(p.cardBg), style.BorderWidth(1), style.BorderColor(p.border)).
		Children(fn)
}

// metricCard renders a compact summary stat tile with uniform vertical rhythm
// and hover tooltips whenever value or subtitle text could be ellipsized.
func metricCard(label, value, sub string) ui.Element {
	p := paletteOf()
	fullSub := strings.TrimSpace(sub)
	if sub == "" {
		sub = "\u00a0"
	}
	return ui.Column().
		Style(style.Grow(1), style.Basis(0), style.MinWidth(150), style.Padding(12, 14), style.Gap(4), style.Radius(8), style.Background(p.cardBg), style.BorderWidth(1), style.BorderColor(p.border)).
		Children(func() {
			ui.Text(label).Style(style.FontSize(11.5), style.TextColor(p.muted), style.SingleLine(true))
			valEl := ui.Text(value).Style(style.FontSize(16), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))
			if len([]rune(value)) > 12 {
				valEl.Tooltip(value)
			}
			subEl := ui.Text(sub).Style(style.FontSize(11.5), style.TextColor(p.muted), style.SingleLine(true))
			if fullSub != "" {
				subEl.Tooltip(fullSub)
			}
		})
}

// compactButton renders a secondary compact button with optically centered CJK/Latin breathing room.
func compactButton(label string) ui.Element {
	return ui.Button(label).Style(style.Padding(4, 12, 6, 12), style.Radius(6), style.FontSize(11.5))
}

// compactPrimaryButton renders an accented compact button with optically centered CJK/Latin breathing room
// and matching height to compactButton (which carries a 1px theme border).
func compactPrimaryButton(label string) ui.Element {
	return ui.PrimaryButton(label).Style(style.Padding(4, 12, 6, 12), style.Radius(6), style.FontSize(11.5), style.BorderWidth(1), style.BorderColor(style.Transparent))
}

// tooltipBelow attaches a hover/focus tooltip below anchor so top-bar / sidebar-header controls never overlap macOS traffic lights.
func tooltipBelow(anchor ui.Element, text string) ui.Element {
	if text == "" {
		return anchor
	}
	return anchor.Tooltip(text).TooltipPlacement(ui.Placement{Side: ui.SideBottom, Offset: 6})
}

// tooltipRight attaches a hover/focus tooltip to the right of collapsed rail icons so tooltips never overlap traffic lights or neighboring icons.
func tooltipRight(anchor ui.Element, text string) ui.Element {
	if text == "" {
		return anchor
	}
	return anchor.Tooltip(text).TooltipPlacement(ui.Placement{Side: ui.SideRight, Offset: 6})
}

// sourceSelectOptions builds parallel canonical keys (Source.String()) and clean human-readable
// labels (path-first, omitting redundant local user@host prefix when unambiguous) for ui.Select.
func sourceSelectOptions(sources []*kopia.SourceStatus, st kopia.RepoSnapshotState) (keys, labels []string) {
	keys = make([]string, len(sources))
	labels = make([]string, len(sources))
	pathCount := make(map[string]int, len(sources))
	for _, s := range sources {
		pathCount[s.Source.Path]++
	}
	localUser, localHost := "", ""
	if st.Sources != nil {
		localUser = st.Sources.LocalUsername
		localHost = st.Sources.LocalHost
	}
	if (localUser == "" || localHost == "") && st.Status != nil {
		if localUser == "" {
			localUser = st.Status.Username
		}
		if localHost == "" {
			localHost = st.Status.Hostname
		}
	}
	for i, s := range sources {
		src := s.Source
		keys[i] = src.String()
		isLocal := localUser != "" && localHost != "" && src.UserName == localUser && src.Host == localHost
		if src.Path != "" && isLocal && pathCount[src.Path] <= 1 {
			labels[i] = src.Path
		} else if src.Path != "" && (src.UserName != "" || src.Host != "") {
			labels[i] = fmt.Sprintf("%s (%s@%s)", src.Path, src.UserName, src.Host)
		} else {
			labels[i] = keys[i]
		}
	}
	return keys, labels
}

// statusPill renders a restrained semantic pill badge.
func statusPill(text string, fg, bg style.Color) ui.Element {
	return ui.Row().
		Style(style.Align(style.Center), style.Padding(2, 9, 4, 9), style.Radius(999), style.Background(bg), style.NoShrink(true)).
		Children(func() {
			ui.Text(text).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true))
		})
}

// pillBadge renders a sleek, optically centered count or info pill.
func pillBadge[V ui.StringValue](text V, accent bool) ui.Element {
	p := paletteOf()
	bg := style.Palette.SurfaceHover
	fg := p.text
	if accent {
		bg = style.Palette.Accent
		fg = style.Palette.AccentText
	}
	return ui.Row().
		Style(
			style.Align(style.Center), style.Justify(style.Center),
			style.MinWidth(18), style.Height(18), style.Padding(0, 6, 1, 6),
			style.Radius(999), style.Background(bg), style.NoShrink(true),
		).
		Children(func() {
			ui.Text(text).Style(
				style.FontSize(10.5), style.FontWeight(600), style.FontFeatures("tnum"),
				style.TextColor(fg), style.SingleLine(true),
			)
		})
}

// tableStatusPill adapts badge contrast automatically when rendered inside a selected row.
func tableStatusPill(selected bool, text string, fg, bg style.Color) ui.Element {
	if selected {
		return statusPill(text, style.Hex("#ffffff"), style.RGBA(255, 255, 255, 0.22))
	}
	return statusPill(text, fg, bg)
}

// tableStatusPillDyn renders a reactive table status pill whose contrast tracks row selection without remounting.
func tableStatusPillDyn(selected func() bool, text string, fg, bg style.Color) ui.Element {
	return ui.Row().
		Style(
			style.Align(style.Center),
			style.Padding(2, 9, 4, 9),
			style.Radius(999),
			style.Background(func() style.Color {
				if selected() {
					return style.RGBA(255, 255, 255, 0.22)
				}
				return bg
			}),
			style.NoShrink(true),
		).
		Children(func() {
			ui.Text(text).Style(
				style.FontSize(11),
				style.FontWeight(500),
				style.TextColor(func() style.Color {
					if selected() {
						return style.Hex("#ffffff")
					}
					return fg
				}),
				style.SingleLine(true),
			)
		})
}

// tableRowColors returns high-contrast foreground tokens for selected vs unselected table/list rows.
func tableRowColors(selected bool) (primary, secondary, iconAccent style.Color) {
	if selected {
		return style.Palette.AccentText, style.RGBA(255, 255, 255, 0.84), style.Palette.AccentText
	}
	p := paletteOf()
	return p.text, p.muted, p.accent
}

// emptyState renders a centered calm empty state message with optional primary action.
func emptyState(icon *ui.SVG, title, subtitle, actionLabel string, onAction func()) {
	p := paletteOf()
	ui.Column().
		Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Padding(32), style.Gap(10)).
		Children(func() {
			if icon != nil {
				ui.Icon(icon).Style(style.FontSize(28), style.TextColor(p.muted))
			}
			ui.Text(title).Style(style.FontSize(15), style.FontWeight(600))
			if subtitle != "" {
				ui.Text(subtitle).Style(style.FontSize(12.5), style.TextColor(p.muted), style.MaxWidth(420), style.TextAlign(style.Center))
			}
			if actionLabel != "" && onAction != nil {
				ui.PrimaryButton(actionLabel).Style(style.Margin(6, 0, 0, 0)).OnClick(onAction)
			}
		})
}

// storageBackendSummary resolves a clean storage backend label and detail line for direct backends
// and Kopia Repository Server connections (where Status.Storage is empty and Status.APIServerURL is set).
func storageBackendSummary(prof config.RepoProfile, st kopia.RepoSnapshotState) (title, detail string) {
	hint := strings.TrimSpace(prof.StorageHint)
	if st.Status != nil {
		if storage := strings.TrimSpace(st.Status.Storage); storage != "" {
			return strings.ToUpper(storage), hint
		}
		if srvURL := strings.TrimSpace(st.Status.APIServerURL); srvURL != "" {
			return "Kopia Server", srvURL
		}
	}
	if hint != "" {
		if kind, rest, ok := strings.Cut(hint, ":"); ok {
			kind = strings.TrimSpace(kind)
			rest = strings.TrimSpace(rest)
			if strings.EqualFold(kind, "server") {
				return "Kopia Server", rest
			}
			if kind != "" {
				return strings.ToUpper(kind), rest
			}
		}
		return "—", hint
	}
	return "—", ""
}

// formatBytes formats byte counts cleanly (e.g. "1.42 GB", "840 KB").
func formatBytes(b int64) string {
	if b < 0 {
		b = 0
	}
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit && exp < 5; n /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"KB", "MB", "GB", "TB", "PB", "EB"}
	val := float64(b) / float64(div)
	if val >= 100 {
		return fmt.Sprintf("%.0f %s", val, suffixes[exp])
	}
	if val >= 10 {
		return fmt.Sprintf("%.1f %s", val, suffixes[exp])
	}
	return fmt.Sprintf("%.2f %s", val, suffixes[exp])
}

func formatTimestamp(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func formatShortTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	now := time.Now()
	loc := t.Local()
	if loc.Year() == now.Year() && loc.YearDay() == now.YearDay() {
		return loc.Format("15:04:05")
	}
	return loc.Format("2006-01-02 15:04")
}

func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	m := int(d.Minutes())
	s := int(d.Seconds()) % 60
	if m < 60 {
		return fmt.Sprintf("%dm %ds", m, s)
	}
	h := m / 60
	m = m % 60
	return fmt.Sprintf("%dh %dm", h, m)
}
