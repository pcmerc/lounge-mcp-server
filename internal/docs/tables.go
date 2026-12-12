package docs

// Tables in documents, as data: Excel sheets (cells in their real columns),
// CSV and TSV files, and the tables in Word documents. Bots query them with
// Query (filter, group, sum…) instead of reading numbers out of text, so
// totals are exact.
//
// Everything is bounded: tables, rows, columns and cell sizes, and the
// parsing never runs anything from the file.

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
)

// Table is one table: its column names and rows of cells (as text).
type Table struct {
	Name    string     `json:"name"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

const (
	maxTables    = 60
	maxTableRows = 100_000
	maxTableCols = 200
	maxCell      = 2000
)

// ErrNoTables: the document has no tables the Lounge can read as data.
var ErrNoTables = errors.New("this document has no tables (spreadsheets, CSV and TSV files, and tables in Word documents have)")

// Tables reads a document's tables.
func Tables(name string, data []byte) ([]Table, error) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	var raw [][][]string
	var names []string
	var err error
	switch ext {
	case "csv", "tsv", "tab":
		sep := ','
		if ext != "csv" || (bytes.Count(firstLine(data), []byte("\t")) > bytes.Count(firstLine(data), []byte(","))) {
			sep = '\t'
		} else if bytes.Count(firstLine(data), []byte(";")) > bytes.Count(firstLine(data), []byte(",")) {
			sep = ';' // European spreadsheets
		}
		var rows [][]string
		rows, err = readCSV(data, sep)
		raw, names = [][][]string{rows}, []string{strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))}
	case "xlsx":
		raw, names, err = xlsxTables(data)
	case "docx":
		raw, err = docxTables(data)
		for i := range raw {
			names = append(names, fmt.Sprintf("Table %d", i+1))
		}
	default:
		return nil, ErrNoTables
	}
	if err != nil {
		return nil, err
	}
	var out []Table
	for i, rows := range raw {
		if t, ok := makeTable(names[i], rows); ok {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, ErrNoTables
	}
	return out, nil
}

func firstLine(b []byte) []byte {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return b[:i]
	}
	return b
}

func readCSV(data []byte, sep rune) ([][]string, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	text, err := decodeText(data)
	if err != nil {
		return nil, err
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = sep
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.ReuseRecord = false
	var rows [][]string
	for len(rows) <= maxTableRows {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", len(rows)+1, err)
		}
		rows = append(rows, rec)
	}
	return rows, nil
}

// makeTable: the first row with text is the header; empty rows and columns
// at the edges go; cells are trimmed and capped.
func makeTable(name string, rows [][]string) (Table, bool) {
	start := 0
	for start < len(rows) && strings.TrimSpace(strings.Join(rows[start], "")) == "" {
		start++
	}
	if start >= len(rows) {
		return Table{}, false
	}
	width := 0
	for _, r := range rows[start:] {
		for j := len(r) - 1; j >= 0; j-- {
			if strings.TrimSpace(r[j]) != "" {
				width = max(width, j+1)
				break
			}
		}
	}
	width = min(width, maxTableCols)
	if width == 0 {
		return Table{}, false
	}
	cell := func(r []string, j int) string {
		if j >= len(r) {
			return ""
		}
		c := strings.TrimSpace(r[j])
		if len(c) > maxCell {
			c = c[:maxCell]
		}
		return c
	}
	t := Table{Name: name}
	seen := map[string]int{}
	for j := 0; j < width; j++ {
		c := strings.Join(strings.Fields(cell(rows[start], j)), " ")
		if c == "" {
			c = colLetter(j)
		}
		if n := seen[strings.ToLower(c)]; n > 0 {
			c = fmt.Sprintf("%s (%d)", c, n+1)
		}
		seen[strings.ToLower(c)]++
		t.Columns = append(t.Columns, c)
	}
	for _, r := range rows[start+1:] {
		row := make([]string, width)
		empty := true
		for j := range row {
			row[j] = cell(r, j)
			empty = empty && row[j] == ""
		}
		if !empty {
			t.Rows = append(t.Rows, row)
		}
		if len(t.Rows) >= maxTableRows {
			break
		}
	}
	return t, true
}

// colLetter: 0 → A, 26 → AA.
func colLetter(j int) string {
	s := ""
	for j++; j > 0; j = (j - 1) / 26 {
		s = string(rune('A'+(j-1)%26)) + s
	}
	return s
}

// colIndex: "BC12" → 54 (the column of a cell reference), -1 if none.
func colIndex(ref string) int {
	n := 0
	i := 0
	for ; i < len(ref) && ref[i] >= 'A' && ref[i] <= 'Z'; i++ {
		n = n*26 + int(ref[i]-'A'+1)
		if n > 16384 {
			return -1
		}
	}
	if i == 0 {
		return -1
	}
	return n - 1
}

func openZip(data []byte) (map[string]*zip.File, func(string) ([]byte, error), error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, errors.New("not a valid Office file")
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	read := func(name string) ([]byte, error) {
		f, ok := files[name]
		if !ok {
			return nil, errors.New("missing " + name)
		}
		if f.UncompressedSize64 > maxUnzipped {
			return nil, errors.New("a part of the file is too big")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		b, err := io.ReadAll(io.LimitReader(rc, maxUnzipped+1))
		if len(b) > maxUnzipped {
			return nil, errors.New("a part of the file is too big")
		}
		return b, err
	}
	return files, read, nil
}

func xlsxTables(data []byte) ([][][]string, []string, error) {
	files, read, err := openZip(data)
	if err != nil {
		return nil, nil, err
	}
	var shared []string
	if b, err := read("xl/sharedStrings.xml"); err == nil {
		var cur strings.Builder
		in, inT := false, false
		walkXML(b, func(tok xml.Token) {
			switch t := tok.(type) {
			case xml.StartElement:
				switch t.Name.Local {
				case "si":
					in = true
					cur.Reset()
				case "t":
					inT = in
				case "rPh":
					in = false
				}
			case xml.EndElement:
				switch t.Name.Local {
				case "si":
					shared = append(shared, cur.String())
					in = false
				case "t":
					inT = false
				case "rPh":
					in = true
				}
			case xml.CharData:
				if inT {
					cur.Write(t)
				}
			}
		})
	}
	var sheetNames []string
	if b, err := read("xl/workbook.xml"); err == nil {
		walkXML(b, func(tok xml.Token) {
			if t, ok := tok.(xml.StartElement); ok && t.Name.Local == "sheet" {
				for _, a := range t.Attr {
					if a.Name.Local == "name" {
						sheetNames = append(sheetNames, a.Value)
					}
				}
			}
		})
	}
	var out [][][]string
	var names []string
	for i, name := range numbered(files, "xl/worksheets/sheet") {
		if i >= maxTables {
			break
		}
		b, err := read(name)
		if err != nil {
			return nil, nil, err
		}
		var rows [][]string
		var row []string
		cellType, val, inV, col := "", "", false, 0
		walkXML(b, func(tok xml.Token) {
			switch t := tok.(type) {
			case xml.StartElement:
				switch t.Name.Local {
				case "row":
					row = nil
					col = 0
				case "c":
					cellType, val = "", ""
					c := -1
					for _, a := range t.Attr {
						switch a.Name.Local {
						case "t":
							cellType = a.Value
						case "r":
							c = colIndex(a.Value)
						}
					}
					if c >= 0 {
						col = c
					}
				case "v", "t":
					inV = true
				}
			case xml.EndElement:
				switch t.Name.Local {
				case "v", "t":
					inV = false
				case "c":
					if cellType == "s" {
						if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && n >= 0 && n < len(shared) {
							val = shared[n]
						}
					}
					if col < maxTableCols {
						for len(row) <= col {
							row = append(row, "")
						}
						row[col] = val
					}
					col++
				case "row":
					if len(rows) < maxTableRows+1 {
						rows = append(rows, row)
					}
				}
			case xml.CharData:
				if inV {
					val += string(t)
				}
			}
		})
		out = append(out, rows)
		title := fmt.Sprintf("Sheet %d", i+1)
		if i < len(sheetNames) {
			title = sheetNames[i]
		}
		names = append(names, title)
	}
	return out, names, nil
}

func docxTables(data []byte) ([][][]string, error) {
	_, read, err := openZip(data)
	if err != nil {
		return nil, err
	}
	b, err := read("word/document.xml")
	if err != nil {
		return nil, err
	}
	var out [][][]string
	var rows [][]string
	var row []string
	var cell strings.Builder
	depth, inT := 0, false
	walkXML(b, func(tok xml.Token) {
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "tbl":
				depth++
				if depth == 1 {
					rows = nil
				}
			case "tr":
				if depth == 1 {
					row = nil
				}
			case "tc":
				if depth == 1 {
					cell.Reset()
				}
			case "t":
				inT = depth >= 1
			case "p":
				if depth >= 1 && cell.Len() > 0 {
					cell.WriteString(" ")
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "tbl":
				if depth == 1 && len(out) < maxTables {
					out = append(out, rows)
				}
				depth--
			case "tr":
				if depth == 1 && len(rows) < maxTableRows+1 {
					rows = append(rows, row)
				}
			case "tc":
				if depth == 1 {
					row = append(row, cell.String())
				}
			case "t":
				inT = false
			}
		case xml.CharData:
			if inT {
				cell.Write(t)
			}
		}
	})
	return out, nil
}
