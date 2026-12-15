package htmlsanitizer

import (
	"strings"
	"testing"
)

func TestStripHidden(t *testing.T) {
	in := `<html><head><style>
/* .commented { display:none } */
.mobile, div.m-only { display: none; max-height: 0 }
.desk { width: 600px }
@media (max-width: 600px) { .mobile { display: block !important } .desk { display: none !important } }
</style></head><body>
<p>KEEP-text</p>
<div class="desk"><img src="https://x/KEEP-desktop.png"></div>
<div class="mobile"><img src="https://x/DROP-mobile-class.png"></div>
<div class="m-only extra"><img src="https://x/DROP-mobile-tagclass.png"></div>
<div style="display:none;max-height:0;mso-hide:all"><img src="https://x/DROP-inline.png"></div>
<div style="max-height:0px;overflow:hidden">DROP-preheader</div>
<div style="max-height:600px;overflow:hidden">KEEP-capped</div>
<table style="mso-hide:all"><tr><td>KEEP-mso-hide-only</td></tr></table>
<span hidden>DROP-hidden-attr</span>
<div class="commented">KEEP-commented-rule</div>
</body></html>`
	out := string(NewLibSanitizer().SanitizeBytes([]byte(in)))
	for _, w := range []string{"KEEP-text", "KEEP-desktop", "KEEP-capped", "KEEP-mso-hide-only", "KEEP-commented-rule"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %s in %s", w, out)
		}
	}
	if strings.Contains(out, "DROP") {
		t.Errorf("hidden content kept: %s", out)
	}
}

func TestStripHiddenLeavesPlainHTMLAlone(t *testing.T) {
	in := []byte(`<p>hello <b>there</b></p>`)
	if got := StripHidden(in); string(got) != string(in) {
		t.Errorf("changed: %s", got)
	}
}

func TestStripHiddenEvaluatesMediaQueriesAtDesktopWidth(t *testing.T) {
	in := `<html><head><style>
@media only screen and (min-width: 580px) { .hide-on-mobile{display:block !important;} .hide-on-desktop{display:none !important;} }
.hide-on-desktop{display:block;} .hide-on-mobile{display:none;}
@media screen and (max-width: 480px) { .wide{display:none !important} .narrow{display:block !important} }
.narrow{display:none}
.late{display:none} .late{display:block}
@media (prefers-color-scheme: dark) { .light{display:none} }
@media print { .screen-only{display:none} }
.forced{display:block !important}
</style></head><body>
<div class="hide-on-mobile">KEEP-desktop-copy</div>
<div class="hide-on-desktop">DROP-mobile-copy</div>
<div class="wide">KEEP-wide</div>
<div class="narrow">DROP-narrow</div>
<div class="late">KEEP-later-rule-shows</div>
<div class="light">KEEP-light</div>
<div class="screen-only">KEEP-screen</div>
<div class="forced" style="display:none">KEEP-important-beats-inline</div>
<div class="plain" style="display:none">DROP-inline</div>
</body></html>`
	out := string(StripHidden([]byte(in)))
	for _, w := range []string{"KEEP-desktop-copy", "KEEP-wide", "KEEP-later-rule-shows", "KEEP-light", "KEEP-screen", "KEEP-important-beats-inline"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %s", w)
		}
	}
	for _, w := range []string{"DROP-mobile-copy", "DROP-narrow", "DROP-inline"} {
		if strings.Contains(out, w) {
			t.Errorf("kept %s", w)
		}
	}
}
