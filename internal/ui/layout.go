package ui

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/go-i2p/i2p-vanitygen/internal/address"
	"github.com/go-i2p/i2p-vanitygen/internal/generator"
	"github.com/go-i2p/i2p-vanitygen/internal/updater"
	"github.com/go-i2p/i2p-vanitygen/internal/version"
)

const (
	gutter       = unit.Dp(24) // window side padding
	headerTop    = unit.Dp(12)
	headerHeight = unit.Dp(44)
	copiedFor    = 1500 * time.Millisecond // how long the copy button reads "Copied"
)

// controls holds the widget state for the main window.
type controls struct {
	prefixEditor    widget.Editor
	startBtn        widget.Clickable
	saveBtn         widget.Clickable
	copyBtn         widget.Clickable
	coreSlider      widget.Float
	gpuToggle       widget.Bool
	endlessToggle   widget.Bool
	soundToggle     widget.Bool
	autoSaveToggle  widget.Bool
	modePrefixBtn   widget.Clickable
	modeSuffixBtn   widget.Clickable
	modeContainsBtn widget.Clickable
	netI2PBtn       widget.Clickable
	netTorBtn       widget.Clickable
	scrollList      widget.List
	maxCores        int
	copiedAt        time.Time

	// Update banner and dialogs
	updateBannerBtn   widget.Clickable
	updateDismissBtn  widget.Clickable
	updateInstallBtn  widget.Clickable
	updateCancelBtn   widget.Clickable
	savePromptSave    widget.Clickable
	savePromptDiscard widget.Clickable

	// Header menu
	menuOpen        bool
	menuBtn         widget.Clickable
	menuScrim       widget.Clickable
	menuReleaseBtn  widget.Clickable
	menuSiteBtn     widget.Clickable
	menuDonateBtn   widget.Clickable
	menuKeysDirBtn  widget.Clickable
	menuOpenKeysBtn widget.Clickable
}

// view is a snapshot of the state fields that background goroutines write.
type view struct {
	running  bool
	status   string
	speed    string
	elapsed  string
	checked  string
	estimate string
	longest  string
	results  []generator.Result
	saved    bool              // the keys of all results are saved
	prefixes []string          // patterns the results were searched with
	resMode  address.MatchMode // match mode the results were searched with
	suffix   string            // network suffix (.b32.i2p or .onion)
	update   *updater.Release
}

func (s *state) snapshot() view {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := view{
		running:  s.running,
		status:   s.status,
		speed:    s.speed,
		elapsed:  s.elapsed,
		checked:  s.checked,
		estimate: s.estimate,
		longest:  s.longest,
		results:  append([]generator.Result(nil), s.results...),
		saved:    s.saved,
		prefixes: s.matchPrefixes,
		resMode:  s.resMode,
		suffix:   s.scheme.Suffix(),
	}
	if s.updateAvailable {
		v.update = s.updateRelease
	}
	return v
}

// layoutFrame draws the whole window: the app, then any menu or dialog on top.
func layoutFrame(gtx layout.Context, th *material.Theme, s *state, c *controls) {
	paint.Fill(gtx.Ops, colorBg)
	layoutApp(gtx, th, s, c)

	if c.menuOpen {
		layoutMenu(gtx, th, c, s.keysFolderName())
	}

	s.mu.Lock()
	showUpdate := s.showUpdateOverlay
	showSave := s.showSavePrompt
	s.mu.Unlock()
	if showUpdate {
		layoutUpdateOverlay(gtx, th, s, c)
	}
	if showSave {
		layoutSavePromptOverlay(gtx, th, c)
	}
}

func layoutApp(gtx layout.Context, th *material.Theme, s *state, c *controls) layout.Dimensions {
	v := s.snapshot()

	// Settings are locked while a search is running
	settings := func(w layout.Widget) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			if v.running {
				gtx = gtx.Disabled()
			}
			return w(gtx)
		}
	}

	var sections []layout.Widget
	if v.update != nil {
		sections = append(sections, func(gtx layout.Context) layout.Dimensions {
			return layoutUpdateBanner(gtx, th, v.update, c)
		})
	}
	sections = append(sections,
		settings(func(gtx layout.Context) layout.Dimensions {
			return layoutNetworkSelector(gtx, th, s, c)
		}),
		settings(func(gtx layout.Context) layout.Dimensions {
			return layoutPrefix(gtx, th, s, c, v)
		}),
		settings(func(gtx layout.Context) layout.Dimensions {
			return layoutComputePanel(gtx, th, s, c)
		}),
		func(gtx layout.Context) layout.Dimensions {
			label, st := "Start search", btnPrimary
			switch {
			case v.running:
				label, st = "Stop", btnDanger
			case len(v.results) > 0:
				label, st = "Search again", btnNeutral
			}
			return actionBtn(gtx, th, &c.startBtn, label, st, 52, 16)
		},
		func(gtx layout.Context) layout.Dimensions {
			return layoutStatus(gtx, th, v)
		},
		func(gtx layout.Context) layout.Dimensions {
			return layoutResults(gtx, th, c, v)
		},
	)

	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Header stays put; everything below scrolls
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: headerTop, Left: gutter, Right: gutter}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layoutHeader(gtx, th, c)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			list := material.List(th, &c.scrollList)
			list.AnchorStrategy = material.Overlay
			list.Indicator.MinorWidth = unit.Dp(8)
			list.Indicator.Color = colorRaisedBdr
			list.Indicator.HoverColor = colorAccent
			return list.Layout(gtx, len(sections), func(gtx layout.Context, index int) layout.Dimensions {
				in := layout.Inset{Top: unit.Dp(20), Left: gutter, Right: gutter}
				if index == len(sections)-1 {
					in.Bottom = unit.Dp(24)
				}
				return in.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return sections[index](gtx)
				})
			})
		}),
	)
}

func layoutHeader(gtx layout.Context, th *material.Theme, c *controls) layout.Dimensions {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(uiLabel(th, 20, "Vanity Generator", colorText, font.Bold).Layout),
				layout.Rigid(hspace(10)),
				layout.Rigid(monoLabel(th, 12, version.Version, colorLabel, font.Normal).Layout),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutMenuBtn(gtx, c)
		}),
	)
}

func layoutMenuBtn(gtx layout.Context, c *controls) layout.Dimensions {
	sz := image.Pt(gtx.Dp(headerHeight), gtx.Dp(headerHeight))
	gtx.Constraints = layout.Exact(sz)
	return c.menuBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg, border, fg := colorCard, colorCardBorder, colorText
		switch {
		case c.menuOpen:
			bg, border, fg = colorAccentBg, colorAccent, colorAccent
		case c.menuBtn.Hovered():
			bg, border = colorRaised, colorRaisedBdr
		}
		fillRRect(gtx, sz, 10, bg, border)
		pointer.CursorPointer.Add(gtx.Ops)

		// Three dots
		r := gtx.Dp(2)
		step := gtx.Dp(7)
		for i := -1; i <= 1; i++ {
			center := image.Pt(sz.X/2+i*step, sz.Y/2)
			dot := clip.Ellipse{Min: center.Sub(image.Pt(r, r)), Max: center.Add(image.Pt(r, r))}
			paint.FillShape(gtx.Ops, fg, dot.Op(gtx.Ops))
		}
		return layout.Dimensions{Size: sz}
	})
}

// layoutMenu draws the header menu popover over a scrim that closes it.
// keysFolder is the name of the folder keys are saved in.
func layoutMenu(gtx layout.Context, th *material.Theme, c *controls, keysFolder string) {
	c.menuScrim.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		sz := gtx.Constraints.Max
		paint.FillShape(gtx.Ops, color.NRGBA{A: 0x66}, clip.Rect{Max: sz}.Op())
		return layout.Dimensions{Size: sz}
	})

	w := gtx.Dp(248)
	x := gtx.Constraints.Max.X - gtx.Dp(gutter) - w
	y := gtx.Dp(headerTop + headerHeight + 8)
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(w, gtx.Constraints.Max.Y-y)}

	panel(gtx, 12, colorRaised, colorRaisedBdr, layout.UniformInset(unit.Dp(6)), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return menuItem(gtx, th, &c.menuKeysDirBtn, "Save keys to", monoLabel(th, 12, keysFolder, colorLabel, font.Normal).Layout)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return menuToggle(gtx, th, &c.autoSaveToggle, "Save keys automatically")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return menuItem(gtx, th, &c.menuOpenKeysBtn, "Open keys folder", func(gtx layout.Context) layout.Dimensions {
					return arrowIcon(gtx, 16, colorLabel)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return hairline(gtx, colorRaisedBdr)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return menuItem(gtx, th, &c.menuReleaseBtn, "Release notes", monoLabel(th, 12, version.Version, colorLabel, font.Normal).Layout)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return menuItem(gtx, th, &c.menuSiteBtn, "StormyCloud website", func(gtx layout.Context) layout.Dimensions {
					return arrowIcon(gtx, 16, colorLabel)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return hairline(gtx, colorRaisedBdr)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return menuItem(gtx, th, &c.menuDonateBtn, "Donate", func(gtx layout.Context) layout.Dimensions {
					return heartIcon(gtx, 16, colorLabel)
				})
			}),
		)
	})
}

func menuItem(gtx layout.Context, th *material.Theme, btn *widget.Clickable, label string, trailing layout.Widget) layout.Dimensions {
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(44))
	gtx.Constraints = layout.Exact(sz)
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return menuRow(gtx, th, btn.Hovered(), label, trailing)
	})
}

// menuToggle is a menu item that turns a setting on and off. A click anywhere
// on it flips the switch.
func menuToggle(gtx layout.Context, th *material.Theme, b *widget.Bool, label string) layout.Dimensions {
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(44))
	gtx.Constraints = layout.Exact(sz)
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		off := colorRaisedBdr
		if b.Hovered() {
			off = colorBg // the hovered item has the color of an off switch
		}
		return menuRow(gtx, th, b.Hovered(), label, func(gtx layout.Context) layout.Dimensions {
			return toggleSwitch(gtx, b.Value, off)
		})
	})
}

// menuRow draws a menu item: its label, and something at the trailing edge.
func menuRow(gtx layout.Context, th *material.Theme, hovered bool, label string, trailing layout.Widget) layout.Dimensions {
	sz := gtx.Constraints.Max
	if hovered {
		fillRRect(gtx, sz, 8, colorRaisedBdr, color.NRGBA{})
	}
	pointer.CursorPointer.Add(gtx.Ops)
	return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return row(gtx, 44, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, uiLabel(th, 14, label, colorText, font.Medium).Layout),
				layout.Rigid(trailing),
			)
		})
	})
}

func layoutUpdateBanner(gtx layout.Context, th *material.Theme, rel *updater.Release, c *controls) layout.Dimensions {
	return panel(gtx, 12, colorAccentBg, colorAccent, layout.UniformInset(unit.Dp(14)), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(uiLabel(th, 14, fmt.Sprintf("Update available: %s", rel.TagName), colorAccent, font.SemiBold).Layout),
			layout.Rigid(vspace(10)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return actionBtn(gtx, th, &c.updateDismissBtn, "Later", btnOnAccent, 40, 14)
					}),
					layout.Rigid(hspace(12)),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return actionBtn(gtx, th, &c.updateBannerBtn, "Update now", btnPrimary, 40, 14)
					}),
				)
			}),
		)
	})
}

// modal dims the window and centers a dialog card with a title and body text.
func modal(gtx layout.Context, th *material.Theme, title, body string, extra ...layout.FlexChild) layout.Dimensions {
	paint.Fill(gtx.Ops, colorOverlay)

	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: gutter, Right: gutter}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			maxW := gtx.Dp(380)
			if gtx.Constraints.Max.X > maxW {
				gtx.Constraints.Max.X = maxW
			}
			return panel(gtx, 12, colorRaised, colorRaisedBdr, layout.UniformInset(unit.Dp(20)), func(gtx layout.Context) layout.Dimensions {
				children := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := uiLabel(th, 18, title, colorText, font.Bold)
						lbl.Alignment = text.Middle
						return lbl.Layout(gtx)
					}),
					layout.Rigid(vspace(12)),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := uiLabel(th, 14, body, colorTextBody, font.Medium)
						lbl.Alignment = text.Middle
						return lbl.Layout(gtx)
					}),
					layout.Rigid(vspace(16)),
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, append(children, extra...)...)
			})
		})
	})
}

func layoutUpdateOverlay(gtx layout.Context, th *material.Theme, s *state, c *controls) layout.Dimensions {
	s.mu.Lock()
	downloading := s.updateDownloading
	progress := s.updateProgress
	done := s.updateDone
	doneErr := s.updateDoneError
	rel := s.updateRelease
	s.mu.Unlock()

	var msg string
	switch {
	case doneErr != "":
		msg = doneErr
	case done:
		msg = "Update installed successfully.\nRestart to use " + rel.TagName + "."
	case downloading:
		pct := int(progress * 100)
		msg = fmt.Sprintf("Downloading update... %d%%", pct)
	default:
		msg = fmt.Sprintf("Version %s is available.\nYou are running %s.",
			rel.TagName, version.Version)
	}

	return modal(gtx, th, "Software Update", msg,
		// Progress bar
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !downloading {
				return layout.Dimensions{}
			}
			return layout.Inset{Bottom: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layoutProgressBar(gtx, progress)
			})
		}),

		// Buttons
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			switch {
			case done:
				return actionBtn(gtx, th, &c.updateInstallBtn, "Restart now", btnPrimary, 44, 14)
			case doneErr != "":
				return actionBtn(gtx, th, &c.updateCancelBtn, "Close", btnNeutral, 44, 14)
			case downloading:
				return actionBtn(gtx, th, &c.updateCancelBtn, "Cancel", btnNeutral, 44, 14)
			}
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return actionBtn(gtx, th, &c.updateCancelBtn, "Cancel", btnNeutral, 44, 14)
				}),
				layout.Rigid(hspace(12)),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return actionBtn(gtx, th, &c.updateInstallBtn, "Install & restart", btnPrimary, 44, 14)
				}),
			)
		}),
	)
}

func layoutSavePromptOverlay(gtx layout.Context, th *material.Theme, c *controls) layout.Dimensions {
	return modal(gtx, th, "Unsaved Keys", "You have unsaved keys.\nWould you like to save them before continuing?",
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return actionBtn(gtx, th, &c.savePromptDiscard, "Discard", btnNeutral, 44, 14)
				}),
				layout.Rigid(hspace(12)),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return actionBtn(gtx, th, &c.savePromptSave, "Save keys", btnPrimary, 44, 14)
				}),
			)
		}),
	)
}

func layoutProgressBar(gtx layout.Context, progress float64) layout.Dimensions {
	barHeight := gtx.Dp(6)
	width := gtx.Constraints.Max.X

	rr := barHeight / 2
	track := clip.RRect{
		Rect: image.Rect(0, 0, width, barHeight),
		NE:   rr, NW: rr, SE: rr, SW: rr,
	}
	paint.FillShape(gtx.Ops, colorCardBorder, track.Op(gtx.Ops))

	fillW := int(float64(width) * progress)
	if fillW > 0 {
		fill := clip.RRect{
			Rect: image.Rect(0, 0, fillW, barHeight),
			NE:   rr, NW: rr, SE: rr, SW: rr,
		}
		paint.FillShape(gtx.Ops, colorAccent, fill.Op(gtx.Ops))
	}

	return layout.Dimensions{Size: image.Pt(width, barHeight)}
}

func layoutNetworkSelector(gtx layout.Context, th *material.Theme, s *state, c *controls) layout.Dimensions {
	return panel(gtx, 12, colorCard, colorCardBorder, layout.UniformInset(unit.Dp(4)), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return segmentBtn(gtx, th, &c.netI2PBtn, "I2P", ".b32.i2p", s.network == address.NetworkI2P)
			}),
			layout.Rigid(hspace(4)),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return segmentBtn(gtx, th, &c.netTorBtn, "Tor v3", ".onion", s.network == address.NetworkTorV3)
			}),
		)
	})
}

func segmentBtn(gtx layout.Context, th *material.Theme, btn *widget.Clickable, name, suffix string, active bool) layout.Dimensions {
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(40))
	gtx.Constraints = layout.Exact(sz)
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		fg := colorLabel
		weight := font.SemiBold
		switch {
		case active:
			fillRRect(gtx, sz, 8, colorAccent, color.NRGBA{})
			fg = colorAccentInk
			weight = font.Bold
		case btn.Hovered() && gtx.Enabled():
			fillRRect(gtx, sz, 8, colorCardBorder, color.NRGBA{})
		}
		if gtx.Enabled() {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(uiLabel(th, 14, name, fg, weight).Layout),
				layout.Rigid(hspace(6)),
				layout.Rigid(monoLabel(th, 12, suffix, fg, font.Normal).Layout),
			)
		})
		return layout.Dimensions{Size: sz}
	})
}

func layoutPrefix(gtx layout.Context, th *material.Theme, s *state, c *controls, v view) layout.Dimensions {
	msg, isErr := prefixHint(s)
	header := "PREFIX"
	switch s.matchMode {
	case address.MatchSuffix:
		header = "SUFFIX"
	case address.MatchContains:
		header = "CONTAINS"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, sectionLabel(th, header)),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return modeChip(gtx, th, &c.modePrefixBtn, "Prefix", s.matchMode == address.MatchPrefix)
				}),
				layout.Rigid(hspace(4)),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return modeChip(gtx, th, &c.modeSuffixBtn, "Suffix", s.matchMode == address.MatchSuffix)
				}),
				layout.Rigid(hspace(4)),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return modeChip(gtx, th, &c.modeContainsBtn, "Contains", s.matchMode == address.MatchContains)
				}),
			)
		}),
		layout.Rigid(vspace(8)),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutPrefixField(gtx, th, s, c)
		}),
		layout.Rigid(vspace(8)),
		// Validation error, or what the prefix costs
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			clr := colorLabel
			if isErr {
				clr = colorDangerText
			}
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, monoLabel(th, 12, msg, clr, font.Normal).Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if isErr || len(s.prefixes) == 0 {
						return layout.Dimensions{}
					}
					return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, monoLabel(th, 12, "est. "+v.estimate, colorLabel, font.Normal).Layout)
				}),
			)
		}),
		// An endless search also says how long its longest prefix takes
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if isErr || v.longest == "" {
				return layout.Dimensions{}
			}
			lbl := monoLabel(th, 12, "longest prefix "+v.longest, colorLabel, font.Normal)
			lbl.Alignment = text.End
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, lbl.Layout)
		}),
	)
}

func modeChip(gtx layout.Context, th *material.Theme, btn *widget.Clickable, label string, active bool) layout.Dimensions {
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg, fg := colorCard, colorLabel
		border := colorCardBorder
		weight := font.Medium
		if active {
			bg, fg, border, weight = colorAccentBg, colorAccent, colorAccent, font.SemiBold
		} else if btn.Hovered() && gtx.Enabled() {
			bg = colorRaised
		}
		if gtx.Enabled() {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				fillRRect(gtx, gtx.Constraints.Min, 6, bg, border)
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx,
					uiLabel(th, 11, label, fg, weight).Layout,
				)
			}),
		)
	})
}

func prefixHint(s *state) (msg string, isErr bool) {
	for _, p := range s.prefixes {
		if err := s.scheme.ValidatePrefix(p); err != nil {
			return fmt.Sprintf("%q: %s", p, err.Error()), true
		}
	}
	switch n := len(s.prefixes); n {
	case 0:
		return "Separate multiple prefixes with commas or spaces", false
	case 1:
		l := len(s.prefixes[0])
		unit := "characters"
		if l == 1 {
			unit = "character"
		}
		return fmt.Sprintf("%d %s · ~%s attempts", l, unit, formatAttempts(s.combinedAttempts())), false
	default:
		return fmt.Sprintf("%d prefixes · ~%s attempts", n, formatAttempts(s.combinedAttempts())), false
	}
}

// layoutPrefixField draws the prefix editor with a ghost of the rest of the
// address after whatever has been typed.
func layoutPrefixField(gtx layout.Context, th *material.Theme, s *state, c *controls) layout.Dimensions {
	const size = unit.Sp(22)
	return panel(gtx, 12, colorCard, colorCardBorder, layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16)}, func(gtx layout.Context) layout.Dimensions {
		return row(gtx, 64, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(monoLabel(th, size, ">", colorAccent, font.Normal).Layout),
				layout.Rigid(hspace(10)),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					const hint = "prefix"
					fnt := font.Font{Typeface: typefaceMono, Weight: font.Bold}

					// Monospace, so the ghost starts a whole number of cells in
					typed := c.prefixEditor.Text()
					used := utf8.RuneCountInString(typed)
					if used == 0 {
						used = len(hint)
					}
					if !strings.ContainsAny(typed, ",; \t\n\r") {
						cell := monoCellWidth(gtx, th, fnt, size)
						suffix := s.scheme.Suffix()
						dots := int(float32(gtx.Constraints.Max.X)/cell) - used - len(suffix)
						if dots >= 2 {
							ghost := monoLabel(th, size, strings.Repeat("·", dots)+suffix, colorMuted, font.Normal)
							ghost.MaxLines = 1
							ggtx := gtx
							ggtx.Constraints = layout.Constraints{Max: image.Pt(1e6, gtx.Constraints.Max.Y)}
							off := op.Offset(image.Pt(int(float32(used)*cell+0.5), 0)).Push(gtx.Ops)
							ghost.Layout(ggtx)
							off.Pop()
						}
					}

					ed := material.Editor(th, &c.prefixEditor, hint)
					ed.Font = fnt
					ed.TextSize = size
					ed.Color = colorText
					ed.HintColor = colorMuted
					if !gtx.Enabled() {
						ed.Color = colorTextBody
					}
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return ed.Layout(gtx)
				}),
			)
		})
	})
}

func layoutComputePanel(gtx layout.Context, th *material.Theme, s *state, c *controls) layout.Dimensions {
	rowLabel := func(label string) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Dp(60)
			return uiLabel(th, 14, label, colorText, font.SemiBold).Layout(gtx)
		}
	}

	rows := []layout.Widget{
		// CPU cores
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(rowLabel("CPU")),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					sl := material.Slider(th, &c.coreSlider)
					sl.Color = colorAccent
					return sl.Layout(gtx)
				}),
				layout.Rigid(hspace(16)),
				layout.Rigid(monoLabel(th, 13, fmt.Sprintf("%d / %d", s.cores, c.maxCores), colorText, font.Normal).Layout),
			)
		},
	}
	// GPU acceleration (only shown when GPU is available and scheme supports it in prefix mode)
	if s.gpuAvailable && s.scheme.SupportsGPU() && s.matchMode == address.MatchPrefix {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(rowLabel("GPU")),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					name := "Unknown GPU"
					if len(s.gpuDevices) > s.gpuDevice {
						name = s.gpuDevices[s.gpuDevice].Name
					}
					lbl := monoLabel(th, 13, name, colorLabel, font.Normal)
					lbl.MaxLines = 1
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return lbl.Layout(gtx)
				}),
				layout.Rigid(hspace(16)),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return toggle(gtx, &c.gpuToggle)
				}),
			)
		})
	}
	// Endless mode
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return uiLabel(th, 14, "Keep searching after a match", colorText, font.SemiBold).Layout(gtx)
			}),
			layout.Rigid(hspace(16)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return toggle(gtx, &c.endlessToggle)
			}),
		)
	})

	// Sound notification on match
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return uiLabel(th, 14, "Play sound on match", colorText, font.SemiBold).Layout(gtx)
			}),
			layout.Rigid(hspace(16)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return toggle(gtx, &c.soundToggle)
			}),
		)
	})

	return panel(gtx, 12, colorCard, colorCardBorder, layout.Inset{}, func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(rows)*2)
		for i, r := range rows {
			if i > 0 {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return hairline(gtx, colorCardBorder)
				}))
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return row(gtx, 56, r)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func layoutStatus(gtx layout.Context, th *material.Theme, v view) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return statusDot(gtx, v.running)
				}),
				layout.Rigid(hspace(8)),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return uiLabel(th, 16, v.status, colorText, font.SemiBold).Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if v.elapsed == "" {
						return layout.Dimensions{}
					}
					return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, monoLabel(th, 12, v.elapsed+" elapsed", colorLabel, font.Normal).Layout)
				}),
			)
		}),
		// Speed | Checked
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if v.speed == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layoutLedger(gtx, th, v)
			})
		}),
	)
}

func layoutLedger(gtx layout.Context, th *material.Theme, v view) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		// Rules above, below and between the two columns
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			line := gtx.Dp(1)
			for _, r := range []image.Rectangle{
				image.Rect(0, 0, sz.X, line),
				image.Rect(0, sz.Y-line, sz.X, sz.Y),
				image.Rect(sz.X/2, 0, sz.X/2+line, sz.Y),
			} {
				paint.FillShape(gtx.Ops, colorCardBorder, clip.Rect(r).Op())
			}
			return layout.Dimensions{Size: sz}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: unit.Dp(12), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return stat(gtx, th, "SPEED", v.speed, "keys/sec")
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return stat(gtx, th, "CHECKED", v.checked, "")
						})
					}),
				)
			})
		}),
	)
}

func stat(gtx layout.Context, th *material.Theme, label, value, unitText string) layout.Dimensions {
	if value == "" {
		value = "-"
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(sectionLabel(th, label)),
		layout.Rigid(vspace(4)),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(monoLabel(th, 20, value, colorText, font.Bold).Layout),
				layout.Rigid(hspace(6)),
				layout.Rigid(monoLabel(th, 12, unitText, colorLabel, font.Normal).Layout),
			)
		}),
	)
}

func layoutResults(gtx layout.Context, th *material.Theme, c *controls, v view) layout.Dimensions {
	if len(v.results) == 0 {
		return panel(gtx, 12, color.NRGBA{}, colorRaisedBdr, layout.Inset{}, func(gtx layout.Context) layout.Dimensions {
			sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(64))
			gtx.Constraints = layout.Exact(sz)
			return layout.Center.Layout(gtx, monoLabel(th, 13, "No match yet", colorLabel, font.Normal).Layout)
		})
	}

	count := len(v.results)
	title, meta := "Match found", ""
	copyLabel, saveLabel := "Copy address", "Save keys"
	if count > 1 {
		title = fmt.Sprintf("%d matches found", count)
		copyLabel, saveLabel = "Copy all", fmt.Sprintf("Save all keys (%d)", count)
	} else {
		meta = formatDuration(v.results[0].Duration)
		if n := v.results[0].Attempts; n > 0 {
			meta += " · " + formatUint(n) + " attempts"
		}
	}
	if v.saved {
		saveLabel = "Open keys folder"
	}
	if copied := c.copiedAt.Add(copiedFor); gtx.Now.Before(copied) {
		copyLabel = "Copied"
		gtx.Execute(op.InvalidateCmd{At: copied})
	}

	return panel(gtx, 12, colorAccentBg, colorAccent, layout.UniformInset(unit.Dp(16)), func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return checkIcon(gtx, 18, colorAccent)
					}),
					layout.Rigid(hspace(10)),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return uiLabel(th, 16, title, colorText, font.SemiBold).Layout(gtx)
					}),
					layout.Rigid(monoLabel(th, 12, meta, colorTextBody, font.Normal).Layout),
				)
			}),
		}
		// Show all results, most recent first
		for i := count - 1; i >= 0; i-- {
			addr := v.results[i].Address
			hlStart, hlEnd := matchRange(addr, v.suffix, v.prefixes, v.resMode)
			children = append(children,
				layout.Rigid(vspace(12)),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layoutAddress(gtx, th, addr, hlStart, hlEnd)
				}),
			)
		}
		children = append(children,
			layout.Rigid(vspace(14)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return actionBtn(gtx, th, &c.copyBtn, copyLabel, btnOnAccent, 44, 14)
					}),
					layout.Rigid(hspace(8)),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return actionBtn(gtx, th, &c.saveBtn, saveLabel, btnPrimary, 44, 14)
					}),
				)
			}),
		)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

// matchRange returns the [start, end) character indices of the matched pattern in addr.
func matchRange(addr, suffix string, prefixes []string, mode address.MatchMode) (int, int) {
	base := strings.TrimSuffix(addr, suffix)
	bestStart, bestEnd := 0, 0
	for _, p := range prefixes {
		switch mode {
		case address.MatchSuffix:
			if strings.HasSuffix(base, p) && len(p) > bestEnd-bestStart {
				bestStart = len(base) - len(p)
				bestEnd = len(base)
			}
		case address.MatchContains:
			if idx := strings.Index(base, p); idx >= 0 && len(p) > bestEnd-bestStart {
				bestStart = idx
				bestEnd = idx + len(p)
			}
		default:
			if strings.HasPrefix(base, p) && len(p) > bestEnd-bestStart {
				bestStart = 0
				bestEnd = len(p)
			}
		}
	}
	return bestStart, bestEnd
}

// layoutAddress draws addr wrapped to the available width, with characters in
// [hlStart, hlEnd) highlighted.
func layoutAddress(gtx layout.Context, th *material.Theme, addr string, hlStart, hlEnd int) layout.Dimensions {
	const size = unit.Sp(14)
	cell := monoCellWidth(gtx, th, font.Font{Typeface: typefaceMono}, size)
	perLine := int(float32(gtx.Constraints.Max.X) / cell)
	if perLine < 1 {
		perLine = 1
	}

	var lines []layout.FlexChild
	for start := 0; start < len(addr); start += perLine {
		end := min(start+perLine, len(addr))
		line := addr[start:end]
		s := max(hlStart, start) - start
		e := min(hlEnd, end) - start
		var before, mid, after string
		if s < e && e > 0 && s < len(line) {
			before = line[:s]
			mid = line[s:e]
			after = line[e:]
		} else {
			before = line
		}
		lines = append(lines, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			// Lines are pre-wrapped; don't let rounding wrap them again
			gtx.Constraints = layout.Constraints{Max: image.Pt(1e6, gtx.Constraints.Max.Y)}
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(monoLabel(th, size, before, colorTextBody, font.Normal).Layout),
				layout.Rigid(monoLabel(th, size, mid, colorAccent, font.Bold).Layout),
				layout.Rigid(monoLabel(th, size, after, colorTextBody, font.Normal).Layout),
			)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
}

// --- Reusable drawing helpers ---

type btnStyle struct {
	bg, fg, border color.NRGBA
}

var (
	btnPrimary  = btnStyle{bg: colorAccent, fg: colorAccentInk}
	btnNeutral  = btnStyle{bg: colorCard, fg: colorText, border: colorRaisedBdr}
	btnDanger   = btnStyle{bg: colorDangerBg, fg: colorDangerText, border: colorDanger}
	btnOnAccent = btnStyle{fg: colorText, border: colorAccentBdr} // secondary action on an accent panel
)

// actionBtn draws a full-width button of the given height.
func actionBtn(gtx layout.Context, th *material.Theme, btn *widget.Clickable, label string, st btnStyle, height unit.Dp, size unit.Sp) layout.Dimensions {
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(height))
	gtx.Constraints = layout.Exact(sz)
	radius := unit.Dp(10)
	if height >= 50 {
		radius = 12
	}
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		fillRRect(gtx, sz, radius, st.bg, st.border)
		if btn.Hovered() {
			fillRRect(gtx, sz, radius, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0x14}, color.NRGBA{})
		}
		pointer.CursorPointer.Add(gtx.Ops)
		layout.Center.Layout(gtx, uiLabel(th, size, label, st.fg, font.Bold).Layout)
		return layout.Dimensions{Size: sz}
	})
}

// toggle draws an on/off switch.
func toggle(gtx layout.Context, b *widget.Bool) layout.Dimensions {
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return toggleSwitch(gtx, b.Value, colorRaisedBdr)
	})
}

// toggleSwitch draws the switch of a toggle. off is the color of its track
// when it is off, picked to stand out from what is behind it.
func toggleSwitch(gtx layout.Context, on bool, off color.NRGBA) layout.Dimensions {
	sz := image.Pt(gtx.Dp(44), gtx.Dp(26))
	pad := gtx.Dp(3)
	d := sz.Y - 2*pad

	track, knob, x := off, colorLabel, pad
	if on {
		track, knob, x = colorAccent, colorAccentInk, sz.X-pad-d
	}
	if !gtx.Enabled() {
		track.A = 0x80
	} else {
		pointer.CursorPointer.Add(gtx.Ops)
	}
	fillRRect(gtx, sz, 13, track, color.NRGBA{})
	knobShape := clip.Ellipse{Min: image.Pt(x, pad), Max: image.Pt(x+d, pad+d)}
	paint.FillShape(gtx.Ops, knob, knobShape.Op(gtx.Ops))
	return layout.Dimensions{Size: sz}
}

// panel draws a full-width rounded box behind content. A zero fill or border
// color skips that part.
func panel(gtx layout.Context, radius unit.Dp, fill, border color.NRGBA, inset layout.Inset, content layout.Widget) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			fillRRect(gtx, sz, radius, fill, border)
			return layout.Dimensions{Size: sz}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return inset.Layout(gtx, content)
		}),
	)
}

func fillRRect(gtx layout.Context, sz image.Point, radius unit.Dp, fill, border color.NRGBA) {
	rr := gtx.Dp(radius)
	rrect := clip.RRect{Rect: image.Rectangle{Max: sz}, NE: rr, NW: rr, SE: rr, SW: rr}
	if fill.A != 0 {
		paint.FillShape(gtx.Ops, fill, rrect.Op(gtx.Ops))
	}
	if border.A != 0 {
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rrect.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
	}
}

// row lays out content in a full-width row of fixed height, vertically centered.
func row(gtx layout.Context, height unit.Dp, content layout.Widget) layout.Dimensions {
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(height))
	gtx.Constraints = layout.Constraints{Max: sz}
	m := op.Record(gtx.Ops)
	dims := content(gtx)
	call := m.Stop()
	off := op.Offset(image.Pt(0, (sz.Y-dims.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return layout.Dimensions{Size: sz}
}

func hairline(gtx layout.Context, clr color.NRGBA) layout.Dimensions {
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(1))
	paint.FillShape(gtx.Ops, clr, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}

func statusDot(gtx layout.Context, active bool) layout.Dimensions {
	sz := image.Pt(gtx.Dp(16), gtx.Dp(16))
	clr := colorMuted
	if active {
		clr = colorAccent
		halo := clip.Ellipse{Max: sz}
		paint.FillShape(gtx.Ops, color.NRGBA{R: clr.R, G: clr.G, B: clr.B, A: 0x2e}, halo.Op(gtx.Ops))
	}
	inset := gtx.Dp(4)
	dot := clip.Ellipse{Min: image.Pt(inset, inset), Max: sz.Sub(image.Pt(inset, inset))}
	paint.FillShape(gtx.Ops, clr, dot.Op(gtx.Ops))
	return layout.Dimensions{Size: sz}
}

// strokeIcon strokes a path drawn on a 24-unit grid, scaled to size.
func strokeIcon(gtx layout.Context, size unit.Dp, width float32, clr color.NRGBA, draw func(p *clip.Path, pt func(x, y float32) f32.Point)) layout.Dimensions {
	px := gtx.Dp(size)
	scale := float32(px) / 24
	pt := func(x, y float32) f32.Point { return f32.Pt(x*scale, y*scale) }
	var p clip.Path
	p.Begin(gtx.Ops)
	draw(&p, pt)
	paint.FillShape(gtx.Ops, clr, clip.Stroke{Path: p.End(), Width: width * scale}.Op())
	return layout.Dimensions{Size: image.Pt(px, px)}
}

func checkIcon(gtx layout.Context, size unit.Dp, clr color.NRGBA) layout.Dimensions {
	return strokeIcon(gtx, size, 2.5, clr, func(p *clip.Path, pt func(x, y float32) f32.Point) {
		p.MoveTo(pt(5, 12))
		p.LineTo(pt(10, 17))
		p.LineTo(pt(19, 7))
	})
}

func arrowIcon(gtx layout.Context, size unit.Dp, clr color.NRGBA) layout.Dimensions {
	return strokeIcon(gtx, size, 2, clr, func(p *clip.Path, pt func(x, y float32) f32.Point) {
		p.MoveTo(pt(7, 17))
		p.LineTo(pt(17, 7))
		p.MoveTo(pt(9, 7))
		p.LineTo(pt(17, 7))
		p.LineTo(pt(17, 15))
	})
}

func heartIcon(gtx layout.Context, size unit.Dp, clr color.NRGBA) layout.Dimensions {
	return strokeIcon(gtx, size, 2, clr, func(p *clip.Path, pt func(x, y float32) f32.Point) {
		p.MoveTo(pt(12, 20))
		p.CubeTo(pt(12, 20), pt(5, 15.6), pt(5, 10.5))
		p.CubeTo(pt(5, 7.2), pt(9.5, 5.2), pt(12, 8))
		p.CubeTo(pt(14.5, 5.2), pt(19, 7.2), pt(19, 10.5))
		p.CubeTo(pt(19, 15.6), pt(12, 20), pt(12, 20))
		p.Close()
	})
}

// monoCellWidth measures the advance of one character in a monospace font.
func monoCellWidth(gtx layout.Context, th *material.Theme, fnt font.Font, size unit.Sp) float32 {
	const n = 20
	gtx.Constraints = layout.Constraints{Max: image.Pt(1e6, 1e6)}
	m := op.Record(gtx.Ops)
	lbl := material.Label(th, size, strings.Repeat("0", n))
	lbl.Font = fnt
	lbl.MaxLines = 1
	dims := lbl.Layout(gtx)
	m.Stop()
	return float32(dims.Size.X) / n
}

func uiLabel(th *material.Theme, size unit.Sp, txt string, clr color.NRGBA, weight font.Weight) material.LabelStyle {
	lbl := material.Label(th, size, txt)
	lbl.Color = clr
	lbl.Font.Weight = weight
	return lbl
}

func monoLabel(th *material.Theme, size unit.Sp, txt string, clr color.NRGBA, weight font.Weight) material.LabelStyle {
	lbl := uiLabel(th, size, txt, clr, weight)
	lbl.Font.Typeface = typefaceMono
	return lbl
}

func sectionLabel(th *material.Theme, label string) func(gtx layout.Context) layout.Dimensions {
	return uiLabel(th, 12, label, colorLabel, font.SemiBold).Layout
}

func vspace(dp float32) func(gtx layout.Context) layout.Dimensions {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Spacer{Height: unit.Dp(dp)}.Layout(gtx)
	}
}

func hspace(dp float32) func(gtx layout.Context) layout.Dimensions {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Spacer{Width: unit.Dp(dp)}.Layout(gtx)
	}
}
