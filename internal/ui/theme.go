package ui

import (
	"embed"
	"image/color"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/text"
	"gioui.org/widget/material"
)

var (
	colorBg         = color.NRGBA{R: 0x0a, G: 0x0d, B: 0x10, A: 0xff} // #0a0d10 window
	colorCard       = color.NRGBA{R: 0x11, G: 0x16, B: 0x1b, A: 0xff} // #11161b panels, inputs
	colorCardBorder = color.NRGBA{R: 0x23, G: 0x2b, B: 0x33, A: 0xff} // #232b33 hairlines
	colorRaised     = color.NRGBA{R: 0x16, G: 0x1c, B: 0x22, A: 0xff} // #161c22 menu, dialogs
	colorRaisedBdr  = color.NRGBA{R: 0x2c, G: 0x36, B: 0x40, A: 0xff} // #2c3640 raised border, off switch
	colorText       = color.NRGBA{R: 0xe8, G: 0xed, B: 0xf2, A: 0xff} // #e8edf2
	colorTextBody   = color.NRGBA{R: 0xc5, G: 0xd2, B: 0xda, A: 0xff} // #c5d2da
	colorLabel      = color.NRGBA{R: 0x8a, G: 0x96, B: 0xa3, A: 0xff} // #8a96a3
	colorMuted      = color.NRGBA{R: 0x7a, G: 0x87, B: 0x94, A: 0xff} // #7a8794
	colorAccent     = color.NRGBA{R: 0x00, G: 0xe5, B: 0xff, A: 0xff} // #00e5ff cyan
	colorAccentInk  = color.NRGBA{R: 0x00, G: 0x13, B: 0x18, A: 0xff} // #001318 text on accent
	colorAccentBg   = color.NRGBA{R: 0x0d, G: 0x22, B: 0x28, A: 0xff} // #0d2228 accent-tinted panel
	colorAccentBdr  = color.NRGBA{R: 0x2f, G: 0x6f, B: 0x7c, A: 0xff} // #2f6f7c border on accent panel
	colorDanger     = color.NRGBA{R: 0xff, G: 0x6b, B: 0x6b, A: 0xff} // #ff6b6b
	colorDangerBg   = color.NRGBA{R: 0x1f, G: 0x11, B: 0x13, A: 0xff} // #1f1113
	colorDangerText = color.NRGBA{R: 0xff, G: 0x9c, B: 0x9c, A: 0xff} // #ff9c9c

	// Modal overlay scrim
	colorOverlay = color.NRGBA{A: 0xCC} // semi-transparent black

	// Bundled typefaces (see fonts/).
	typefaceUI   font.Typeface = "Inter"
	typefaceMono font.Typeface = "JetBrains Mono"
)

//go:embed fonts/*.ttf
var fontFS embed.FS

// fontCollection returns the bundled UI fonts, followed by the Go fonts as a
// fallback for anything the Latin subsets don't cover.
func fontCollection() []font.FontFace {
	bundled := []struct {
		file     string
		typeface font.Typeface
		weight   font.Weight
	}{
		{"Inter-Medium.ttf", typefaceUI, font.Medium},
		{"Inter-SemiBold.ttf", typefaceUI, font.SemiBold},
		{"Inter-Bold.ttf", typefaceUI, font.Bold},
		{"JetBrainsMono-Regular.ttf", typefaceMono, font.Normal},
		{"JetBrainsMono-Bold.ttf", typefaceMono, font.Bold},
	}
	var collection []font.FontFace
	for _, b := range bundled {
		data, err := fontFS.ReadFile("fonts/" + b.file)
		if err != nil {
			continue
		}
		face, err := opentype.Parse(data)
		if err != nil {
			continue
		}
		collection = append(collection, font.FontFace{
			Font: font.Font{Typeface: b.typeface, Weight: b.weight},
			Face: face,
		})
	}
	return append(collection, gofont.Collection()...)
}

func applyDarkTheme(th *material.Theme) {
	th.Palette.Bg = colorBg
	th.Palette.Fg = colorText
	th.Palette.ContrastBg = colorAccent
	th.Palette.ContrastFg = colorAccentInk

	// Enable system fonts alongside the bundled ones.
	th.Shaper = text.NewShaper(text.WithCollection(fontCollection()))

	th.Face = typefaceUI
}
