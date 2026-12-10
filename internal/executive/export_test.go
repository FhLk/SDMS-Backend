package executive

import (
	"bytes"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func sampleReport() Report {
	semester := int16(2)
	metrics := withRates(Metrics{TopicCount: 4, RequiredCount: 10, SubmittedCount: 7, OnTimeCount: 5, LateCount: 2, PendingCount: 1, OverdueCount: 2})
	prior := withRates(Metrics{TopicCount: 3, RequiredCount: 8, SubmittedCount: 4, OnTimeCount: 4, OverdueCount: 4})
	report := Report{Period: Period{Year: 2569, Semester: &semester}, GeneratedAt: time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)}
	report.PreviousPeriod = previousPeriod(report.Period)
	report.School = compare(metrics, prior)
	for _, name := range []string{"ฝ่ายวิชาการ", "ฝ่ายงบประมาณ", "ฝ่ายบุคคล", "ฝ่ายทั่วไป"} {
		report.Divisions = append(report.Divisions, DivisionComparison{Division: Division{Name: name}, Comparison: compare(metrics, prior)})
	}
	for index := range 4 {
		point := TrendPeriod{Year: int16(2568 + index/2), Semester: int16(1 + index%2), School: metrics}
		for _, division := range report.Divisions {
			point.Divisions = append(point.Divisions, DivisionMetrics{Division: division.Division, Metrics: metrics})
		}
		report.Trend = append(report.Trend, point)
	}
	return report
}

func TestWorkbookContainsNativeDataAndLiteralNames(t *testing.T) {
	report := sampleReport()
	report.Divisions[0].Division.Name = "=HYPERLINK(\"https://example.com\")"
	content, err := ExportXLSX(report)
	if err != nil {
		t.Fatal(err)
	}
	file, err := excelize.OpenReader(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if len(file.GetSheetList()) != 3 {
		t.Fatal("missing report sheets")
	}
	value, err := file.GetCellValue("สรุป", "I5")
	if err != nil || value != "70.00%" {
		t.Fatalf("submission rate: %q, %v", value, err)
	}
	value, err = file.GetCellValue("เปรียบเทียบฝ่าย", "A5")
	if err != nil || value != report.Divisions[0].Division.Name {
		t.Fatalf("literal division name: %q, %v", value, err)
	}
	formula, err := file.GetCellFormula("เปรียบเทียบฝ่าย", "A5")
	if err != nil || formula != "" {
		t.Fatal("division name interpreted as formula")
	}
	if value, _ := file.GetCellValue("แนวโน้ม", "C5"); value != "ทั้งโรงเรียน" {
		t.Fatalf("trend total missing: %q", value)
	}
}

func TestPDFSupportsThaiAndMultiplePages(t *testing.T) {
	report := sampleReport()
	// Stress pagination with long names; this must remain a valid PDF.
	for range 12 {
		report.Divisions = append(report.Divisions, report.Divisions[0])
	}
	content, err := ExportPDF(report)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(content, []byte("%PDF-")) || !bytes.Contains(content, []byte("%%EOF")) {
		t.Fatal("invalid PDF document")
	}
	if bytes.Count(content, []byte("/Type /Page\n")) < 3 {
		t.Fatal("report did not paginate")
	}
	if !bytes.Contains(content, []byte("/ToUnicode")) {
		t.Fatal("searchable Unicode text layer missing")
	}
}
