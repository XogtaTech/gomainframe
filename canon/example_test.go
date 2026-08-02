package canon_test

import (
	"fmt"
	"log"

	"github.com/xogtatech/gomainframe/canon"
)

// Decode a fixed-length EBCDIC extract with the copybook that describes it.
func Example() {
	copybookText := `
       01  CUSTOMER-RECORD.
           05  CUST-ID        PIC 9(4).
           05  CUST-NAME      PIC X(10).
           05  CUST-BALANCE   PIC S9(5)V99 COMP-3.
`
	// One 18-byte record in cp037: id 0042, name "ACME TOOLS",
	// packed-decimal balance +1234.56.
	data := []byte{
		0xF0, 0xF0, 0xF4, 0xF2, // "0042"
		0xC1, 0xC3, 0xD4, 0xC5, 0x40, 0xE3, 0xD6, 0xD6, 0xD3, 0xE2, // "ACME TOOLS"
		0x01, 0x23, 0x45, 0x6C, // COMP-3 +0123456, scale 2
	}

	rows, err := canon.DecodeFile(copybookText, data, canon.Default())
	if err != nil {
		log.Fatal(err)
	}

	// Integers come back as int64, text as string, and a scaled decimal as an
	// exact decimal string — never a float, which would lose digits.
	fmt.Println(rows[0]["cust_id"])
	fmt.Printf("%q\n", rows[0]["cust_name"])
	fmt.Println(rows[0]["cust_balance"])

	// Output:
	// 42
	// "ACME TOOLS"
	// 1234.56
}

// A copybook member that declares several record layouts — the usual
// header/detail/trailer — decodes in one pass when a discriminator says which
// layout each record uses.
func ExampleRecordSelector() {
	copybookText := `
       01  FILE-HEADER.
           05  HDR-RECTYPE   PIC 9(2).
           05  FILE-NAME     PIC X(6).
       01  FILE-DETAIL.
           05  DTL-RECTYPE   PIC 9(2).
           05  ACCT-NO       PIC 9(6).
`
	data := []byte{
		0xF0, 0xF1, 0xC1, 0xC3, 0xD4, 0xC5, 0x40, 0x40, // "01" + "ACME  "
		0xF0, 0xF2, 0xF1, 0xF2, 0xF3, 0xF4, 0xF5, 0xF6, // "02" + "123456"
	}

	opt := canon.Default()
	opt.RecordSelector = &canon.RecordSelector{
		Offset: 0, Length: 2,
		Map: map[string]string{"01": "FILE-HEADER", "02": "FILE-DETAIL"},
	}

	rows, err := canon.DecodeFile(copybookText, data, opt)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%q\n", rows[0]["file_name"])
	fmt.Println(rows[1]["acct_no"])

	// Output:
	// "ACME"
	// 123456
}
