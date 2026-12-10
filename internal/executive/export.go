package executive

import (
	"fmt"
	"strconv"

	"github.com/xuri/excelize/v2"
)

func reportTitle(report Report) string {
	if report.ScopeDivision != nil {
		return "รายงานการส่งงาน: " + report.ScopeDivision.Name
	}
	return "รายงานการส่งงานสำหรับผู้บริหาร"
}

func reportScopeLabel(report Report) string {
	if report.ScopeDivision != nil {
		return report.ScopeDivision.Name
	}
	return "ทั้งโรงเรียน"
}

func periodLabel(period Period) string {
	if period.Semester == nil {
		return fmt.Sprintf("ปีการศึกษา %d ทั้งปี", period.Year)
	}
	return fmt.Sprintf("ปีการศึกษา %d ภาคเรียน %d", period.Year, *period.Semester)
}

func metricCells(metrics Metrics) []any {
	var submitted, onTime any
	if metrics.SubmissionRate != nil {
		submitted = *metrics.SubmissionRate / 100
	}
	if metrics.OnTimeRate != nil {
		onTime = *metrics.OnTimeRate / 100
	}
	return []any{metrics.TopicCount, metrics.RequiredCount, metrics.SubmittedCount, metrics.OnTimeCount,
		metrics.LateCount, metrics.PendingCount, metrics.OverdueCount, submitted, onTime}
}

var metricHeaders = []any{"หัวข้อ", "ต้องส่ง", "ส่งแล้ว", "ตรงเวลา", "ล่าช้า", "ยังไม่ถึงกำหนด", "เกินกำหนด", "อัตราส่ง", "อัตราตรงเวลา"}

// ExportXLSX writes native numbers and literal strings. No user supplied value
// is interpreted as a formula. Empty denominators remain blank in rate cells.
func ExportXLSX(report Report) ([]byte, error) {
	file := excelize.NewFile()
	defer file.Close()
	if err := file.SetSheetName("Sheet1", "สรุป"); err != nil {
		return nil, err
	}
	for _, name := range []string{"เปรียบเทียบฝ่าย", "แนวโน้ม"} {
		if _, err := file.NewSheet(name); err != nil {
			return nil, err
		}
	}
	headerStyle, err := file.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"}, Fill: excelize.Fill{Type: "pattern", Color: []string{"183F46"}, Pattern: 1}, Alignment: &excelize.Alignment{Vertical: "center", WrapText: true}})
	if err != nil {
		return nil, err
	}
	rateStyle, err := file.NewStyle(&excelize.Style{NumFmt: 10})
	if err != nil {
		return nil, err
	}
	decimalStyle, err := file.NewStyle(&excelize.Style{NumFmt: 2})
	if err != nil {
		return nil, err
	}

	write := func(sheet string, headers []any, rows [][]any, rateColumns []int, changeColumn int) error {
		lastCol, err := excelize.ColumnNumberToName(len(headers))
		if err != nil {
			return err
		}
		metadata := []string{reportTitle(report), periodLabel(report.Period) + " เทียบกับ " + periodLabel(report.PreviousPeriod), "ข้อมูล ณ " + report.GeneratedAt.In(bangkok).Format("2006-01-02 15:04:05 +07:00")}
		for index, text := range metadata {
			cell := "A" + strconv.Itoa(index+1)
			if err := file.SetCellStr(sheet, cell, text); err != nil {
				return err
			}
			if err := file.MergeCell(sheet, cell, lastCol+strconv.Itoa(index+1)); err != nil {
				return err
			}
		}
		if err := file.SetSheetRow(sheet, "A4", &headers); err != nil {
			return err
		}
		if err := file.SetCellStyle(sheet, "A4", lastCol+"4", headerStyle); err != nil {
			return err
		}
		if err := file.SetRowHeight(sheet, 4, 36); err != nil {
			return err
		}
		if err := file.SetColWidth(sheet, "A", lastCol, 17); err != nil {
			return err
		}
		labelColumn := "A"
		if sheet == "แนวโน้ม" {
			labelColumn = "C"
		}
		if err := file.SetColWidth(sheet, labelColumn, labelColumn, 40); err != nil {
			return err
		}
		if sheet == "เปรียบเทียบฝ่าย" {
			if err := file.SetColWidth(sheet, "B", "B", 32); err != nil {
				return err
			}
		}
		for index, values := range rows {
			row := strconv.Itoa(index + 5)
			if err := file.SetSheetRow(sheet, "A"+row, &values); err != nil {
				return err
			}
			for _, column := range rateColumns {
				letter, err := excelize.ColumnNumberToName(column)
				if err != nil {
					return err
				}
				if err := file.SetCellStyle(sheet, letter+row, letter+row, rateStyle); err != nil {
					return err
				}
			}
			if changeColumn > 0 {
				letter, _ := excelize.ColumnNumberToName(changeColumn)
				if err := file.SetCellStyle(sheet, letter+row, letter+row, decimalStyle); err != nil {
					return err
				}
			}
		}
		lastRow := strconv.Itoa(len(rows) + 4)
		if err := file.AutoFilter(sheet, "A4:"+lastCol+lastRow, nil); err != nil {
			return err
		}
		if err := file.SetPanes(sheet, &excelize.Panes{Freeze: true, YSplit: 4, TopLeftCell: "A5", ActivePane: "bottomLeft"}); err != nil {
			return err
		}
		// Include the metric definitions in the exported workbook itself.
		return file.SetCellStr(sheet, "A"+strconv.Itoa(len(rows)+7), "อัตราส่งและอัตราตรงเวลาใช้จำนวนที่ต้องส่งเป็นฐาน; ช่องว่างหมายถึงไม่มีฐานคำนวณ; รวมงานเปิดและปิดรับ")
	}
	rows := [][]any{
		append([]any{periodLabel(report.Period)}, metricCells(report.School.Current)...),
		append([]any{periodLabel(report.PreviousPeriod)}, metricCells(report.School.Previous)...),
	}
	if err := write("สรุป", append([]any{"ช่วงเวลา"}, metricHeaders...), rows, []int{9, 10}, 0); err != nil {
		return nil, err
	}
	rows = make([][]any, 0, len(report.Divisions)*2)
	for _, division := range report.Divisions {
		current := append([]any{division.Division.Name, periodLabel(report.Period)}, metricCells(division.Current)...)
		var change any
		if division.SubmissionRateChange != nil {
			change = *division.SubmissionRateChange
		}
		rows = append(rows, append(current, change))
		previous := append([]any{division.Division.Name, periodLabel(report.PreviousPeriod)}, metricCells(division.Previous)...)
		rows = append(rows, append(previous, nil))
	}
	headers := append(append([]any{"ฝ่าย", "ช่วงเวลา"}, metricHeaders...), "เปลี่ยนแปลง (จุดร้อยละ)")
	if err := write("เปรียบเทียบฝ่าย", headers, rows, []int{10, 11}, 12); err != nil {
		return nil, err
	}
	rows = make([][]any, 0)
	for _, point := range report.Trend {
		if report.ScopeDivision == nil {
			rows = append(rows, append([]any{point.Year, point.Semester, reportScopeLabel(report)}, metricCells(point.School)...))
		}
		for _, division := range point.Divisions {
			rows = append(rows, append([]any{point.Year, point.Semester, division.Division.Name}, metricCells(division.Metrics)...))
		}
	}
	if err := write("แนวโน้ม", append([]any{"ปีการศึกษา", "ภาคเรียน", "ฝ่าย"}, metricHeaders...), rows, []int{11, 12}, 0); err != nil {
		return nil, err
	}
	buffer, err := file.WriteToBuffer()
	if err != nil {
		return nil, fmt.Errorf("write executive workbook: %w", err)
	}
	return buffer.Bytes(), nil
}
