package main

import "github.com/egoist/mygo/ui"

// Palette references and application-specific contrast adjustments are documented
// in README.md. Palettes are immutable; each window passes its own appearance to
// controls and paint callbacks, so changing a theme cannot recolor another view.
type themeColors struct {
	Paper, Surface, Divider, Text, Muted ui.Color
	Accent, AccentText                   ui.Color
	Success, Warning, Danger             ui.Color
	Routes                               [4]ui.Color
}

type colorPreset struct {
	ID, Name, Description string
	Light, Dark           themeColors
}

func colors(background, surface, divider, text, muted, accent, onAccent, success, warning, danger string, routes [4]string) themeColors {
	p := themeColors{
		Paper: ui.Hex(background), Surface: ui.Hex(surface), Divider: ui.Hex(divider), Text: ui.Hex(text), Muted: ui.Hex(muted),
		Accent: ui.Hex(accent), AccentText: ui.Hex(onAccent), Success: ui.Hex(success), Warning: ui.Hex(warning), Danger: ui.Hex(danger),
	}
	for i, hex := range routes {
		p.Routes[i] = ui.Hex(hex)
	}
	return p
}

var colorPresets = []colorPreset{
	{
		ID: "paper", Name: "纸色雾紫", Description: "暖纸色与石墨灰 · 原有配色",
		Light: colors("#F6F5F1", "#EEEEE8", "#DDDED6", "#20221E", "#666B61", "#71639E", "#FFFFFF", "#3F765E", "#8B651C", "#A54640",
			[4]string{"#6783AE", "#B57C6C", "#8F78B0", "#448D91"}),
		Dark: colors("#20211F", "#2B2C29", "#3C3D38", "#F0F0E8", "#A5A79C", "#BAA9DC", "#24221F", "#91C98D", "#E8BE68", "#F29B8F",
			[4]string{"#8CA4CA", "#D49C8C", "#B19BD1", "#70B4B8"}),
	},
	{
		ID: "nord", Name: "Nord 冰川", Description: "蓝灰底色与冰蓝强调",
		Light: colors("#ECEFF4", "#E5E9F0", "#CDD5E0", "#2E3440", "#4C566A", "#486A96", "#FFFFFF", "#466846", "#806019", "#A3404E",
			[4]string{"#5E81AC", "#A77557", "#927399", "#488382"}),
		Dark: colors("#2E3440", "#3B4252", "#4C566A", "#ECEFF4", "#BBC5D5", "#88C0D0", "#2E3440", "#A3BE8C", "#EBCB8B", "#E79A9F",
			[4]string{"#88C0D0", "#DDA985", "#C3A0BD", "#8FBCBB"}),
	},
	{
		ID: "everforest", Name: "Everforest 森林", Description: "米白与灰绿 · 自然柔和",
		Light: colors("#FFFBEF", "#F2EFDF", "#E0DCC7", "#414D52", "#626D60", "#576B37", "#FFFFFF", "#45694A", "#85651C", "#AF4444",
			[4]string{"#488799", "#A57548", "#9C7590", "#60875A"}),
		Dark: colors("#2D353B", "#343F44", "#475258", "#D3C6AA", "#A5B1A7", "#A7C080", "#2D353B", "#A7C080", "#DBBC7F", "#F09092",
			[4]string{"#7FBBB3", "#E69875", "#D699B6", "#83C092"}),
	},
	{
		ID: "catppuccin", Name: "Catppuccin 柔紫", Description: "Latte 浅色与 Mocha 深色",
		Light: colors("#EFF1F5", "#E6E9EF", "#CCD0DA", "#4C4F69", "#5C5F77", "#7956A8", "#FFFFFF", "#427037", "#8A5A13", "#B43251",
			[4]string{"#557DB2", "#B07B58", "#9573AA", "#458B8F"}),
		Dark: colors("#1E1E2E", "#313244", "#45475A", "#CDD6F4", "#BAC2DE", "#CBA6F7", "#1E1E2E", "#A6E3A1", "#F9E2AF", "#F38BA8",
			[4]string{"#89B4FA", "#FAB387", "#CBA6F7", "#94E2D5"}),
	},
}

type appearance struct {
	dark   bool
	preset *colorPreset
}

func presetForID(id string) *colorPreset {
	for i := range colorPresets {
		if colorPresets[i].ID == id {
			return &colorPresets[i]
		}
	}
	return &colorPresets[0]
}

func (a *desktopApp) appearance() appearance {
	return appearance{dark: a.dark, preset: presetForID(a.themeID)}
}

func (look appearance) colors() themeColors {
	preset := look.preset
	if preset == nil {
		preset = &colorPresets[0]
	}
	if look.dark {
		return preset.Dark
	}
	return preset.Light
}

func (look appearance) withDark(dark bool) appearance {
	look.dark = dark
	return look
}

func (a *desktopApp) appearancePicker(c *ui.Context) {
	kicker(c, "配色方案", a.appearance())
	width, _ := c.Size()
	columns := 4
	if width < 1120 {
		columns = 2
	}
	ui.Column(c).Grid().Columns(columns).FillWidth().Gap(12).Children(func() {
		for i := range colorPresets {
			preset := &colorPresets[i]
			selected := preset.ID == a.appearance().preset.ID
			button := ui.ButtonBase(c.Key(preset.ID)).Label(preset.Name).FillWidth().Padding(14).Radius(12).OnClick(func() {
				a.themeID = preset.ID
				a.savePreferences()
			})
			background := sheet(a.appearance())
			if selected {
				background = accent(a.appearance()).Mix(background, .90)
			} else if button.Hovered() {
				background = background.Mix(ink(a.appearance()), .04)
			}
			button.Background(background).Children(func() {
				ui.Column(c).FillWidth().Gap(10).Children(func() {
					ui.Box(c).FillWidth().Height(62).Draw(func(p *ui.Painter, r ui.Rect) {
						for side, colors := range []themeColors{preset.Light, preset.Dark} {
							w := (r.W - 8) / 2
							x := r.X + float32(side)*(w+8)
							p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, colors.Paper, 7)
							p.Fill(ui.Rect{X: x + 8, Y: r.Y + 9, W: w - 16, H: 24}, colors.Surface, 4)
							p.Fill(ui.Rect{X: x + 13, Y: r.Y + 16, W: 24, H: 10}, colors.Accent, 5)
							p.Fill(ui.Rect{X: x + 8, Y: r.Y + 42, W: w * .3, H: 4}, colors.Text, 2)
							p.Fill(ui.Rect{X: x + 8, Y: r.Y + 51, W: w * .45, H: 3}, colors.Muted, 1)
						}
					})
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, preset.Name).Grow(1).FontSize(14).FontWeight(600).TextColor(ink(a.appearance()))
						if selected {
							ui.Icon(c, iconCheck).Size(16, 16).TextColor(accent(a.appearance()))
						}
					})
					label(c, preset.Description, 12, muted(a.appearance()))
				})
			})
		}
	})
	label(c, "每套配色均有浅色与深色版本，选择后立即生效并自动保存。", 12, muted(a.appearance()))
}
