# moth

A FHIR HTTP REST API client for Go.

Uses [fhires](https://github.com/orsinium-labs/fhires) for encoding and decoding resources. See [fire](https://github.com/orsinium-labs/fire) if you're looking for a FHIR server framework.

## Installation

```bash
go get github.com/orsinium-labs/moth
```

## Usage

```go
client := moth.New("https://example.com/fhir")
ctx := context.TODO()
patientID := "13"
patient, err := client.Read[fhires.Patient](ctx, patientID)
```
