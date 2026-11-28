package shell

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
)

// QuickNoteView renders the floating pure-MyGo Quick Note capture window built strictly on
// design.TextField, design.TextAreaField, design.Badge, design.PrimaryButton, and design.GhostButton.
// Saves straight into local SQLite WAL via noteops and closes cleanly.
func (a *App) QuickNoteView(c *ui.Context) {
	a.st.ApplyTheme(c)
	theme.SetNativeHeaderSupported(c.Vibrancy())

	if c.Shortcut(ui.Cmd, ui.KeyEnter) {
		a.saveQuickNote(true)
	}
	if c.Shortcut(0, ui.KeyEscape) {
		if !a.toaster.DismissFront() {
			a.closeQuickNoteWindow()
		}
	}

	c.Root().Background(design.ColorBackground())

	ui.Column(c).Key("qn-root").Fill().Background(design.ColorBackground()).Children(func() {
		// Frameless draggable topbar
		ui.Row(c).Key("qn-topbar").
			FillWidth().
			Height(44).
			Padding(0, 14, 0, trafficLightsInset(c)).
			Gap(8).
			AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).
			BorderColor(design.ColorBorder()).
			Shrink(0).
			DragWindow().
			Children(func() {
				design.Icon(c, "file-plus", 16, design.ColorForeground())
				ui.Text(c, "Quick Note").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					FontWeight(600).
					TextColor(design.ColorForeground())
				ui.Spacer(c)
				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
					design.Kbd(c, "⌘")
					design.Kbd(c, "↵")
					ui.Text(c, "Save").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
					design.Kbd(c, "Esc")
					ui.Text(c, "Close").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
				})
			})

		// Body capture form
		ui.Column(c).Key("qn-form").
			FillWidth().
			Grow(1).
			Shrink(1).
			MinHeight(0).
			Padding(16, 18).
			Gap(12).
			Children(func() {
				design.TextField(c, fmt.Sprintf("qn-title-%d", a.qnDraftSeq), &a.qnTitle, "Untitled",
					design.WithOnSubmit(func(string) { a.qnFocusBody = true }),
				)

				bodyEl := design.TextAreaField(c, fmt.Sprintf("qn-body-%d", a.qnDraftSeq), &a.qnBody, "Write a quick note…",
					design.WithFieldMinHeight(240),
				)
				bodyEl.Grow(1).Shrink(1)
				if a.qnFocusBody {
					bodyEl.Focus()
					a.qnFocusBody = false
				}

				// Interactive tags row (design.Badge + compact design.TextField)
				ui.Column(c).Key("qn-tags-section").FillWidth().Gap(8).Shrink(0).Children(func() {
					if len(a.qnTags) > 0 {
						ui.Row(c).
							Key("qn-tags-list").
							FillWidth().
							Gap(6).
							Wrap().
							AlignItems(ui.Center).
							Transition(design.WithMotion(c, design.TransitionCollapse())).
							Children(func() {
							for idx, tg := range a.qnTags {
								tagName := tg
								design.NewBadge("#"+tagName).
									ID(fmt.Sprintf("qn-tag-%d", idx)).
									Closable().
									OnClose(func() { a.removeQuickNoteTag(tagName) }).
									Render(c)
							}
						})
					}
					ui.Row(c).Key("qn-tag-input-row").FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						design.TextField(c, "qn-tag-input", &a.qnTagDraft, "Add tag…",
							design.WithFieldSize(design.FieldSm),
							design.WithLeadingIcon("hash"),
							design.WithOnSubmit(func(string) { a.commitQuickNoteTagDraft() }),
						).Grow(1)
						design.GhostButton("qn-tag-add").
							Size(design.ButtonSm).
							Icon("plus").
							Label("Add").
							Disabled(strings.TrimSpace(a.qnTagDraft) == "").
							OnClick(func() { a.commitQuickNoteTagDraft() }).
							Render(c)
					})
				})
			})

		// Footer actions
		ui.Row(c).Key("qn-footer").
			FillWidth().
			Padding(10, 18).
			Gap(8).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			BorderWidth(1, 0, 0, 0).
			BorderColor(design.ColorBorder()).
			Shrink(0).
			Children(func() {
				design.GhostButton("qn-close-btn").
					Size(design.ButtonSm).
					Label("Cancel").
					OnClick(func() { a.closeQuickNoteWindow() }).
					Render(c)

				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					design.OutlineButton("qn-save-new-btn").
						Size(design.ButtonSm).
						Label("Save & New").
						OnClick(func() { a.saveQuickNote(false) }).
						Render(c)
					design.PrimaryButton("qn-save-btn").
						Size(design.ButtonSm).
						Icon("check").
						Label("Save & Close").
						OnClick(func() { a.saveQuickNote(true) }).
						Render(c)
				})
			})
	})

	a.toaster.Render(c)
}

func (a *App) commitQuickNoteTagDraft() {
	raw := strings.TrimSpace(a.qnTagDraft)
	a.qnTagDraft = ""
	if raw == "" {
		return
	}
	for _, part := range strings.Split(raw, ",") {
		clean := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), "#"))
		if clean == "" {
			continue
		}
		if !slices.Contains(a.qnTags, clean) {
			a.qnTags = append(a.qnTags, clean)
		}
	}
}

func (a *App) removeQuickNoteTag(tag string) {
	out := make([]string, 0, len(a.qnTags))
	for _, t := range a.qnTags {
		if t != tag {
			out = append(out, t)
		}
	}
	a.qnTags = out
}

func (a *App) closeQuickNoteWindow() {
	a.mu.Lock()
	fn := a.qnCloseFn
	a.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (a *App) saveQuickNote(closeAfter bool) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	a.commitQuickNoteTagDraft()

	title := strings.TrimSpace(a.qnTitle)
	body := strings.TrimSpace(a.qnBody)
	if title == "" && body == "" {
		a.ToastInfo("Enter content before saving")
		return
	}

	tags := append([]string(nil), a.qnTags...)
	created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
		Title:   title,
		Content: body,
		Tags:    tags,
	})
	if err != nil {
		a.ToastError("Failed to save Quick Note", err.Error())
		return
	}

	a.qnTitle = ""
	a.qnBody = ""
	a.qnTags = nil
	a.qnTagDraft = ""
	a.qnDraftSeq++

	a.st.RefreshAsync()
	a.ToastSuccess("Saved to Mote", noteDisplayTitle(created.Title, created.Excerpt))
	if closeAfter {
		a.closeQuickNoteWindow()
	}
}
