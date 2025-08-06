package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log"
	"os"
	"strings"
	// Available if you need it!
	// "github.com/xwb1989/sqlparser"
)

// Usage: your_program.sh sample.db .dbinfo
func main() {
	databaseFilePath := os.Args[1]
	command := os.Args[2]

	switch command {
	case ".dbinfo":
		databaseFile, err := os.Open(databaseFilePath)
		if err != nil {
			log.Fatal(err)
		}

		header := make([]byte, 120)

		_, err = databaseFile.Read(header)
		if err != nil {
			log.Fatal(err)
		}

		var pageSize uint16
		if err := binary.Read(bytes.NewReader(header[16:18]), binary.BigEndian, &pageSize); err != nil {
			fmt.Println("Failed to read integer:", err)
			return
		}

		var noOfTables uint16
		if err := binary.Read(bytes.NewReader(header[103:105]), binary.BigEndian, &noOfTables); err != nil {
			fmt.Println("Failed to read integer:", err)
			return
		}

		// You can use print statements as follows for debugging, they'll be visible when running tests.
		fmt.Fprintln(os.Stderr, "Logs from your program will appear here!")

		fmt.Printf("database page size: %v", pageSize)
		fmt.Printf("\nnumber of tables: %v", noOfTables)

	case ".tables":
		databaseFile, err := os.Open(databaseFilePath)
		if err != nil {
			log.Fatal(err)
		}
		defer databaseFile.Close()

		// Read the first 100 bytes to get the header
		header := make([]byte, 100)
		_, err = databaseFile.ReadAt(header, 0)
		if err != nil {
			log.Fatal(err)
		}
		pageSize := int(binary.BigEndian.Uint16(header[16:18]))
		if pageSize == 1 {
			pageSize = 65536 // SQLite uses 65536 bytes if value is 1
		}

		// Read the first page (page 1, 0-based offset)
		page := make([]byte, pageSize) // 4096 is the default SQLite page size, but you could read 100 bytes first to get the real size
		_, err = databaseFile.ReadAt(page, 0)
		if err != nil {
			log.Fatal(err)
		}

		// parse header
		headerOffset := 100 // first 100 bytes are the database header
		pageHeader := page[headerOffset:]
		if len(pageHeader) < 12 {
			log.Fatal("Page header is too short")
		}
		numCells := binary.BigEndian.Uint16(pageHeader[3:5])
		cellPtrArrayEnd := 8 + 2*int(numCells)
		if cellPtrArrayEnd > len(pageHeader) {
			log.Fatal("Cell pointer array end exceeds page header length")
		}
		cellPtrArray := pageHeader[8:cellPtrArrayEnd]

		var tableNames []string

		for i := 0; i < int(numCells); i++ {
			cellOffset := binary.BigEndian.Uint16(cellPtrArray[i*2 : i*2+2])
			if int(cellOffset) >= len(pageHeader) {
				continue // skip if cell offset is out of bounds
			}
			cell := pageHeader[cellOffset:]

			// parse varint: record size
			_, n1 := parseVarint(cell)
			cell = cell[n1:]

			// parse varint: rowid (skip)
			_, n2 := parseVarint(cell)
			cell = cell[n2:]

			// parse varint: header size
			headerSize, n3 := parseVarint(cell)
			headerStart := n3
			if int(headerSize) > len(cell) {
				continue // skip malformed cell
			}
			header := cell[:headerSize]
			body := cell[headerSize:]

			// parse serial types(unknown number of columns, but we expect at least 5)
			serials := []int{}
			offset := headerStart
			for offset < len(header) {
				val, n := parseVarint(header[offset:])
				serials = append(serials, int(val))
				offset += n
			}
			// defensive: need at least 3 columns for type, name, and tbl_name
			if len(serials) < 3 {
				continue
			}

			// Parse body columns
			bodyOffset := 0
			// type column (serials[0] is the first column)
			typeLen := 0
			if serials[0] >= 13 {
				// If the first serial is 13 or more, it indicates a text type
				// The length is calculated as (serial - 13) / 2
				// Note: SQLite uses a variable-length encoding for text, so we need to handle it accordingly
				typeLen = (serials[0] - 13) / 2
			}
			typeVal := ""
			if typeLen > 0 && bodyOffset+typeLen <= len(body) {
				// If the type length is valid, extract the type value
				// Note: SQLite uses a variable-length encoding for text, so we need to handle it accordingly
				typeVal = string(body[bodyOffset : bodyOffset+typeLen])
			}
			bodyOffset += typeLen

			// name column (serials[1] is the second column)
			nameLen := 0
			if serials[1] >= 13 {
				// If the second serial is 13 or more, it indicates a text type
				// The length is calculated as (serial - 13) / 2
				// Note: SQLite uses a variable-length encoding for text, so we need to handle it accordingly
				// We assume the name is always present in the second column
				nameLen = (serials[1] - 13) / 2
			}
			if nameLen > 0 && bodyOffset+nameLen <= len(body) {
				// If the name length is valid, extract the name
				// Note: SQLite uses a variable-length encoding for text, so we need to handle it accordingly
				// name = string(body[bodyOffset : bodyOffset+nameLen])
			}
			bodyOffset += nameLen // skip the name column

			// tbl_name column (serials[2] is the third column)
			tblNameLen := 0
			if serials[2] >= 13 {
				// If the third serial is 13 or more, it indicates a text type
				// The length is calculated as (serial - 13) / 2
				// Note: SQLite uses a variable-length encoding for text, so we need to handle it accordingly
				// We assume the table name is always present in the third column
				tblNameLen = (serials[2] - 13) / 2
			}
			tblName := ""
			if tblNameLen > 0 && bodyOffset+tblNameLen <= len(body) {
				// If the table name length is valid, extract the table name
				// Note: SQLite uses a variable-length encoding for text, so we need to handle it accordingly
				tblName = string(body[bodyOffset : bodyOffset+tblNameLen])
			}
			bodyOffset += tblNameLen

			fmt.Fprintf(os.Stderr, "typeVal: '%s', tblName: '%s'\n", typeVal, tblName)

			if typeVal == "table" && tblName != "" {
				tableNames = append(tableNames, tblName)
			}
		}

		fmt.Println(strings.Join(tableNames, " "))

	default:
		fmt.Println("Unknown command", command)
		os.Exit(1)
	}
}

// helper func to parse SQLite varint
func parseVarint(buf []byte) (uint64, int) {
	var result uint64
	for i := range buf {
		b := buf[i]
		if i == 8 {
			// If we reach the 9th byte, it means the varint is too large for a 64-bit integer
			// This is a safeguard, as SQLite varints should not exceed 8 bytes.
			result = (result << 8) | uint64(b)
			return result, 9
		}
		// Shift the result left by 7 bits and add the current byte's value (masked to 7 bits)
		result = (result << 7) | uint64(b&0x7F)
		if b&0x80 == 0 {
			// If the most significant bit is not set, we have reached the end of the varint
			return result, i + 1
		}
	}
	return 0, 0 // should not happen if the input is valid
}
