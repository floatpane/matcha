package tui

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/view"
)

const (
	// settingsPreviewRows is the most rows a signature's preview takes, its
	// blank row and title included.
	settingsPreviewRows = 8
	// settingsPreviewMinRows is the fewest rows a preview is cut to: the
	// blank row, the title, a row of the signature and the ellipsis.
	settingsPreviewMinRows = 4
)

// signaturePreview is a signature drawn the way the email view draws it, or
// the error that kept it from being read.
type signaturePreview struct {
	text string
	err  error
}

// refreshSignatures reads the global signature and those of the accounts,
// and draws their previews in the colors of the current theme.
func (m *Settings) refreshSignatures() {
	signature, err := config.LoadSignature()
	m.hasSignature = err == nil && signature != ""
	m.signaturePreview = newSignaturePreview(signature, err)

	m.accountSignatures = make(map[string]bool, len(m.cfg.Accounts))
	m.accountPreviews = make(map[string]signaturePreview, len(m.cfg.Accounts))
	for i := range m.cfg.Accounts {
		account := &m.cfg.Accounts[i]
		signature, err := config.LoadRawAccountSignature(account)
		m.accountSignatures[account.ID] = err == nil && signature != ""
		m.accountPreviews[account.ID] = newSignaturePreview(signature, err)
	}
}

// newSignaturePreview draws signature, which loading returned with err. A
// signature is Markdown, like the rest of an email. Its images are left
// out: a preview must not load anything.
func newSignaturePreview(signature string, err error) signaturePreview {
	if err != nil {
		return signaturePreview{err: err}
	}
	text := printableText(signature)
	rendered, err := view.RenderBody(text, view.BodyMIMETypePlain, nil, H1Style, H2Style, BodyStyle, view.RenderOptions{DisableImages: true})
	// What draws as nothing, such as "<my name>", is shown as it was typed.
	if err == nil && strings.TrimSpace(rendered.Text) != "" {
		text = rendered.Text
	}
	if strings.TrimSpace(text) == "" {
		return signaturePreview{}
	}
	// Only as many rows are kept as could be shown: the rest need not be
	// wrapped on every draw. With the title they are too many, so a long
	// signature still ends in an ellipsis.
	rows := strings.Split(strings.Trim(text, "\n"), "\n")
	return signaturePreview{text: strings.Join(rows[:min(len(rows), settingsPreviewRows)], "\n")}
}

// printableText returns s without the control characters that would move
// the cursor or color the screen, and with spaces for its tabs.
func printableText(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "    ").Replace(s)
	return strings.Map(func(r rune) rune {
		if r != '\n' && (r < 0x20 || (r >= 0x7f && r < 0xa0)) {
			return -1
		}
		return r
	}, s)
}

// rows returns the preview's rows, each at most width cells wide: a blank
// row, a title and the signature. Without a signature there are none.
func (p signaturePreview) rows(width int) []string {
	var text string
	switch {
	case p.err != nil:
		text = lsStyles.danger.Render(tpl("settings_general.signature_error", map[string]any{"error": p.err}))
	case p.text != "":
		text = lsStyles.muted.Render(t("settings_general.signature_preview")) + "\n" + p.text
	default:
		return nil
	}
	return append([]string{""}, strings.Split(lipgloss.Wrap(text, width, ""), "\n")...)
}

// cutPreview returns the rows of a preview that fit in room rows, the last
// one an ellipsis when some are left out, or none when too few would fit.
func cutPreview(rows []string, room int) []string {
	room = min(room, settingsPreviewRows)
	if len(rows) <= room {
		return rows
	}
	if room < settingsPreviewMinRows {
		return nil
	}
	return append(slices.Clone(rows[:room-1]), lsStyles.muted.Render(hintEllipsis))
}
