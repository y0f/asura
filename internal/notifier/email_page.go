package notifier

import "html"

// emailPage is the layout shared by every message. Body and Footer are markup.
type emailPage struct {
	Accent, Label, Title, Body, Footer string
}

func (p emailPage) html() string {
	return `<!DOCTYPE html>
<html lang="en">
<head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head>
<body style="margin:0;padding:0;background:#111111;font-family:system-ui,-apple-system,sans-serif">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#111111;padding:24px 16px;box-sizing:border-box">
<tr><td align="center">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="width:100%;max-width:480px;table-layout:fixed;background:#1a1a1a;border:1px solid #3d3d3d;border-radius:8px;overflow:hidden">
<tr><td style="background:` + p.Accent + `;height:4px"></td></tr>
<tr><td style="padding:24px 20px">
<p style="margin:0 0 4px;font-size:12px;text-transform:uppercase;letter-spacing:.08em;color:#b0b0b0">` + html.EscapeString(p.Label) + `</p>
<h1 style="margin:0;font-size:18px;font-weight:600;color:#ffffff;line-height:1.4;overflow-wrap:anywhere">` + html.EscapeString(p.Title) + `</h1>
</td></tr>
<tr><td style="padding:0 20px 24px">` + p.Body + `</td></tr>
<tr><td style="padding:16px 20px;border-top:1px solid #3d3d3d">
<p style="margin:0;font-size:12px;color:#b0b0b0;line-height:1.6">` + p.Footer + `</p>
</td></tr>
</table>
</td></tr>
</table>
</body>
</html>`
}

func emailText(text string) string {
	return `<p style="margin:0;font-size:14px;color:#dedede;line-height:1.6;overflow-wrap:anywhere">` + html.EscapeString(text) + `</p>`
}

func emailButton(url, label string) string {
	return `<a href="` + html.EscapeString(url) + `" style="display:inline-block;margin-top:16px;max-width:100%;box-sizing:border-box;padding:12px 16px;line-height:1.5;background:#005bbf;color:#fff;font-size:14px;font-weight:600;text-decoration:none;border-radius:6px">` + html.EscapeString(label) + `</a>`
}
