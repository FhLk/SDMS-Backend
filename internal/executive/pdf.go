package executive

import (
	"bytes"
	_ "embed"
	"fmt"
	"strconv"

	"github.com/go-pdf/fpdf"
	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
)

// Sarabun is distributed under the SIL Open Font License in fonts/OFL.txt.
//
//go:embed fonts/Sarabun-Regular.ttf
var sarabun []byte

// pdfText renders shaped glyph outlines so Thai combining marks are positioned
// correctly without a browser or native libraries. An invisible Unicode text
// layer preserves search/copy in PDF readers.
type pdfText struct {
	pdf    *fpdf.Fpdf
	face   *font.Face
	shaper shaping.HarfbuzzShaper
}

func (writer *pdfText) shape(text string, size float64) shaping.Output {
	runes := []rune(text)
	return writer.shaper.Shape(shaping.Input{Text: runes, RunEnd: len(runes), Face: writer.face,
		Size: fixed.Int26_6(size * 64), Direction: di.DirectionLTR, Script: language.Thai, Language: language.NewLanguage("th")})
}

func (writer *pdfText) text(x, baseline float64, text string, size, maxWidth float64) {
	output := writer.shape(text, size)
	if maxWidth > 0 && float64(output.Advance)/64 > maxWidth {
		runes := []rune(text)
		for len(runes) > 0 {
			runes = runes[:len(runes)-1]
			text = string(runes) + "…"
			output = writer.shape(text, size)
			if float64(output.Advance)/64 <= maxWidth {
				break
			}
		}
	}
	pdf := writer.pdf
	pdf.SetFont("Sarabun", "", size)
	pdf.SetTextRenderingMode(3)
	pdf.Text(x, baseline, text)
	pdf.SetTextRenderingMode(0)
	scale := size / float64(writer.face.Upem())
	pen := x
	for _, glyph := range output.Glyphs {
		outline, ok := writer.face.GlyphData(glyph.GlyphID).(font.GlyphOutline)
		if !ok {
			pen += float64(glyph.Advance) / 64
			continue
		}
		originX := pen + float64(glyph.XOffset)/64
		originY := baseline - float64(glyph.YOffset)/64
		var currentX, currentY float64
		contour := false
		for _, segment := range outline.Segments {
			var px, py [3]float64
			for index, point := range segment.Args {
				px[index], py[index] = originX+float64(point.X)*scale, originY-float64(point.Y)*scale
			}
			switch segment.Op {
			case opentype.SegmentOpMoveTo:
				if contour {
					pdf.ClosePath()
				}
				pdf.MoveTo(px[0], py[0])
				currentX, currentY = px[0], py[0]
				contour = true
			case opentype.SegmentOpLineTo:
				pdf.LineTo(px[0], py[0])
				currentX, currentY = px[0], py[0]
			case opentype.SegmentOpQuadTo:
				pdf.CurveBezierCubicTo(currentX+2*(px[0]-currentX)/3, currentY+2*(py[0]-currentY)/3,
					px[1]+2*(px[0]-px[1])/3, py[1]+2*(py[0]-py[1])/3, px[1], py[1])
				currentX, currentY = px[1], py[1]
			case opentype.SegmentOpCubeTo:
				pdf.CurveBezierCubicTo(px[0], py[0], px[1], py[1], px[2], py[2])
				currentX, currentY = px[2], py[2]
			}
		}
		if contour {
			pdf.ClosePath()
			pdf.DrawPath("F")
		}
		pen += float64(glyph.Advance) / 64
	}
}

func percent(value *float64) string {
	if value == nil {
		return "—"
	}
	return fmt.Sprintf("%.2f%%", *value)
}

func rateChange(value *float64) string {
	if value == nil {
		return "—"
	}
	return fmt.Sprintf("%+.2f", *value)
}

func pdfMetricCells(label string, metrics Metrics, change *float64) []string {
	return []string{label, strconv.FormatInt(metrics.TopicCount, 10), strconv.FormatInt(metrics.RequiredCount, 10),
		strconv.FormatInt(metrics.SubmittedCount, 10), strconv.FormatInt(metrics.OnTimeCount, 10), strconv.FormatInt(metrics.LateCount, 10),
		strconv.FormatInt(metrics.PendingCount, 10), strconv.FormatInt(metrics.OverdueCount, 10), percent(metrics.SubmissionRate), rateChange(change)}
}

// ExportPDF produces an A4 landscape report with summary, division comparison
// and four-semester trends. Pagination repeats context and column headers.
func ExportPDF(report Report) ([]byte, error) {
	face, err := font.ParseTTF(bytes.NewReader(sarabun))
	if err != nil {
		return nil, fmt.Errorf("load report font: %w", err)
	}
	pdf := fpdf.New("L", "pt", "A4", "")
	pdf.SetMargins(36, 36, 36)
	pdf.SetAutoPageBreak(false, 36)
	pdf.SetTitle("SDMS Executive Submission Report", false)
	if report.ScopeDivision != nil {
		pdf.SetTitle("SDMS Division Submission Report", false)
	}
	pdf.SetAuthor("SDMS", false)
	pdf.SetCreationDate(report.GeneratedAt)
	pdf.AddUTF8FontFromBytes("Sarabun", "", sarabun)
	writer := pdfText{pdf: pdf, face: face}
	widths := []float64{190, 48, 58, 58, 58, 58, 75, 65, 80, 80}
	headers := []string{"ฝ่าย / ช่วงเวลา", "หัวข้อ", "ต้องส่ง", "ส่งแล้ว", "ตรงเวลา", "ล่าช้า", "ยังไม่ถึงกำหนด", "เกินกำหนด", "อัตราส่ง", "เปลี่ยนแปลง"}
	y := float64(0)
	newPage := func(title string) {
		pdf.AddPage()
		pdf.SetFillColor(24, 63, 70)
		writer.text(36, 51, title, 22, 765)
		writer.text(36, 76, periodLabel(report.Period)+" เทียบกับ "+periodLabel(report.PreviousPeriod), 12, 765)
		writer.text(36, 96, "ข้อมูล ณ "+report.GeneratedAt.In(bangkok).Format("02/01/2006 15:04")+" น. (เวลาไทย)", 10, 765)
		writer.text(36, 552, "รวมงานเปิดและปิดรับ • อัตราส่ง = ส่งแล้ว / ต้องส่ง • เปลี่ยนแปลงเป็นจุดร้อยละ • — หมายถึงไม่มีฐานคำนวณ", 9, 765)
		writer.text(765, 570, strconv.Itoa(pdf.PageNo()), 9, 36)
		y = 116
	}
	tableHeader := func() {
		pdf.SetFillColor(229, 239, 239)
		pdf.Rect(36, y, 770, 28, "F")
		pdf.SetFillColor(24, 63, 70)
		x := float64(36)
		for index, text := range headers {
			writer.text(x+5, y+18, text, 10, widths[index]-10)
			x += widths[index]
		}
		y += 28
	}
	row := func(cells []string) {
		x := float64(36)
		pdf.SetDrawColor(217, 227, 229)
		pdf.Line(36, y+29, 806, y+29)
		pdf.SetFillColor(24, 38, 43)
		for index, text := range cells {
			writer.text(x+5, y+19, text, 10, widths[index]-10)
			x += widths[index]
		}
		y += 30
	}
	newPage(reportTitle(report))
	tableHeader()
	row(pdfMetricCells(reportScopeLabel(report)+" (ปัจจุบัน)", report.School.Current, report.School.SubmissionRateChange))
	row(pdfMetricCells(reportScopeLabel(report)+" (ช่วงก่อน)", report.School.Previous, nil))
	for _, division := range report.Divisions {
		if y+60 > 520 {
			newPage("เปรียบเทียบผลการส่งงานรายฝ่าย")
			tableHeader()
		}
		row(pdfMetricCells(division.Division.Name, division.Current, division.SubmissionRateChange))
		row(pdfMetricCells("ช่วงก่อน: "+division.Division.Name, division.Previous, nil))
	}
	newPage("แนวโน้มการส่งงาน 4 ภาคเรียน")
	for _, point := range report.Trend {
		if y+85 > 520 {
			newPage("แนวโน้มการส่งงาน 4 ภาคเรียน (ต่อ)")
		}
		pdf.SetFillColor(24, 63, 70)
		writer.text(36, y+17, fmt.Sprintf("ปีการศึกษา %d ภาคเรียน %d • %s %s", point.Year, point.Semester, reportScopeLabel(report), percent(point.School.SubmissionRate)), 13, 765)
		y += 25
		for _, division := range point.Divisions {
			if y+23 > 520 {
				newPage(fmt.Sprintf("แนวโน้ม ปี %d ภาคเรียน %d (ต่อ)", point.Year, point.Semester))
			}
			pdf.SetFillColor(24, 63, 70)
			writer.text(42, y+15, division.Division.Name, 10, 180)
			pdf.SetFillColor(229, 239, 239)
			pdf.Rect(230, y+4, 420, 12, "F")
			if division.Metrics.SubmissionRate != nil {
				pdf.SetFillColor(44, 123, 117)
				barWidth := 420 * (*division.Metrics.SubmissionRate) / 100
				pdf.Rect(230, y+4, barWidth, 12, "F")
			}
			pdf.SetFillColor(24, 38, 43)
			writer.text(666, y+15, percent(division.Metrics.SubmissionRate), 10, 70)
			writer.text(738, y+15, fmt.Sprintf("%d/%d", division.Metrics.SubmittedCount, division.Metrics.RequiredCount), 10, 68)
			y += 22
		}
		y += 15
	}
	var buffer bytes.Buffer
	if err := pdf.Output(&buffer); err != nil {
		return nil, fmt.Errorf("write executive PDF: %w", err)
	}
	return buffer.Bytes(), nil
}
