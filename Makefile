# gomainframe — pure-Go EBCDIC/COBOL decode library

.PHONY: build test check fixtures fuzz

build:
	go build ./...

test:
	go test ./...

## check: build + vet + gofmt + tests
check: build
	go vet ./...
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed:"; gofmt -l .; exit 1; }
	go test ./...

## fixtures: regenerate the fixture corpus + oracles
fixtures:
	python3 tools/gen_fixtures.py
	python3 tools/gen_db2_fixtures.py

## fuzz: the three untrusted-input surfaces (one at a time; FUZZTIME=30s make fuzz)
FUZZTIME ?= 30s
fuzz:
	go test ./copybook -run x -fuzz FuzzParse    -fuzztime $(FUZZTIME)
	go test ./decode   -run x -fuzz FuzzDecoders -fuzztime $(FUZZTIME)
	go test ./reader   -run x -fuzz FuzzFraming  -fuzztime $(FUZZTIME)
