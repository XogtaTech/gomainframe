# gomainframe — pure-Go EBCDIC/COBOL decode library

.PHONY: all build test check test-all fixtures fuzz help

.DEFAULT_GOAL := all

## all: build + vet + gofmt + tests (default)
all: check

## build: compile every package
build:
	go build ./...

## test: run the test suite
test:
	go test ./...

## test-all: tests with the race detector
test-all:
	go test -race ./...

## check: build + vet + gofmt + tests
check: build
	go vet ./...
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed:"; gofmt -l .; exit 1; }
	go test ./...

## fixtures: regenerate the fixture corpus + oracles
fixtures:
	python3 tools/gen_fixtures.py
	python3 tools/gen_db2_fixtures.py

## fuzz: the untrusted-input surfaces (one at a time; FUZZTIME=30s make fuzz)
FUZZTIME ?= 30s
fuzz:
	go test ./copybook -run x -fuzz FuzzParse    -fuzztime $(FUZZTIME)
	go test ./decode   -run x -fuzz FuzzDecoders -fuzztime $(FUZZTIME)
	go test ./decode   -run x -fuzz FuzzZonedCharset -fuzztime $(FUZZTIME)
	go test ./reader   -run x -fuzz FuzzFraming  -fuzztime $(FUZZTIME)
	go test ./encode   -run x -fuzz FuzzNumericRoundTrip -fuzztime $(FUZZTIME)
	go test ./encode   -run x -fuzz FuzzFloatRoundTrip -fuzztime $(FUZZTIME)
	go test ./encode   -run x -fuzz FuzzDecFloatRoundTrip -fuzztime $(FUZZTIME)
	go test ./canon    -run x -fuzz FuzzDecodeEncodeDecode -fuzztime $(FUZZTIME)

## help: list the available targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/^## /  /'
