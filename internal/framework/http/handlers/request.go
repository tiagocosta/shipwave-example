package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/go-playground/validator/v10"
)

// maxBodyBytes is the largest JSON body decodeJSON reads.
const maxBodyBytes = 1 << 20 // 1 MB

// Errors of the request body. decodeJSON wraps them, so a handler can tell
// them apart with errors.Is.
var (
	// ErrEmptyBody is a request without a body, which a handler with an
	// optional body (such as refresh with the cookie transport) can accept.
	ErrEmptyBody = errors.New("request body is required")
	// ErrBodyTooLarge is a body over maxBodyBytes, answered with 413.
	ErrBodyTooLarge = fmt.Errorf("request body is too large: the limit is %d bytes", maxBodyBytes)
	// ErrInvalidBody is a body that is not valid JSON for the request.
	ErrInvalidBody = errors.New("invalid JSON body")
)

// validate checks the `validate` tags of the request structs, such as
// `validate:"required,email"` (see github.com/go-playground/validator).
var validate = newValidator()

func newValidator() *validator.Validate {
	v := validator.New(validator.WithRequiredStructEnabled())
	// the messages name the field as the client sends it: "email", not
	// "Email". A field without a json name (or with `json:"-"`) keeps its Go
	// name: the validator uses it when the name is empty.
	v.RegisterTagNameFunc(func(f reflect.StructField) string {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			return ""
		}
		return name
	})
	return v
}

// decodeJSON reads the JSON body of r into dst and checks its `validate` tags.
// Its error is meant for the client, and is answered by RespondValidationError.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)

	if err := dec.Decode(dst); err != nil {
		return decodeError(err)
	}
	// a second value after the object is a malformed body too
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return ErrBodyTooLarge
		}
		return fmt.Errorf("%w: unexpected data after the JSON value", ErrInvalidBody)
	}

	if reflect.Indirect(reflect.ValueOf(dst)).Kind() != reflect.Struct {
		return nil
	}
	if err := validate.Struct(dst); err != nil {
		return validationError(err)
	}
	return nil
}

// decodeError turns an error of encoding/json into a message for the client.
func decodeError(err error) error {
	var tooLarge *http.MaxBytesError
	var syntax *json.SyntaxError
	var wrongType *json.UnmarshalTypeError

	switch {
	case errors.Is(err, io.EOF):
		return ErrEmptyBody
	case errors.As(err, &tooLarge):
		return ErrBodyTooLarge
	case errors.As(err, &syntax), errors.Is(err, io.ErrUnexpectedEOF):
		return fmt.Errorf("%w: malformed JSON", ErrInvalidBody)
	case errors.As(err, &wrongType) && wrongType.Field != "":
		return fmt.Errorf("%w: %s must be %s", ErrInvalidBody, wrongType.Field, jsonType(wrongType.Type))
	case errors.As(err, &wrongType):
		return fmt.Errorf("%w: the body must be %s", ErrInvalidBody, jsonType(wrongType.Type))
	default:
		return fmt.Errorf("%w: %v", ErrInvalidBody, err)
	}
}

// jsonType names a Go type as its JSON value.
func jsonType(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "a boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.Slice, reflect.Array:
		return "an array"
	default:
		return "an object"
	}
}

// validationError joins the failed rules in one message, such as
// "email must be a valid email; password is required".
func validationError(err error) error {
	var failed validator.ValidationErrors
	if !errors.As(err, &failed) {
		return fmt.Errorf("%w: %v", ErrInvalidBody, err)
	}

	messages := make([]string, 0, len(failed))
	for _, fe := range failed {
		messages = append(messages, fe.Field()+" "+ruleMessage(fe))
	}
	return errors.New(strings.Join(messages, "; "))
}

// ruleMessage describes the common rules; add the ones your requests use.
func ruleMessage(fe validator.FieldError) string {
	switch fe.Tag() {
	case "required":
		return "is required"
	case "email":
		return "must be a valid email"
	case "min":
		if unit := sizeUnit(fe.Kind()); unit != "" {
			return "must have at least " + fe.Param() + " " + unit
		}
		return "must be at least " + fe.Param()
	case "max":
		if unit := sizeUnit(fe.Kind()); unit != "" {
			return "must have at most " + fe.Param() + " " + unit
		}
		return "must be at most " + fe.Param()
	case "len":
		if unit := sizeUnit(fe.Kind()); unit != "" {
			return "must have exactly " + fe.Param() + " " + unit
		}
		return "must be " + fe.Param()
	case "oneof":
		return "must be one of: " + strings.ReplaceAll(fe.Param(), " ", ", ")
	case "uuid", "uuid4":
		return "must be a valid UUID"
	case "url":
		return "must be a valid URL"
	default:
		return "failed the " + fe.Tag() + " rule"
	}
}

// sizeUnit is what min, max and len count for a kind: characters of a string,
// items of a list. Numbers have no unit: the rule is on their value.
func sizeUnit(kind reflect.Kind) string {
	switch kind {
	case reflect.String:
		return "characters"
	case reflect.Slice, reflect.Array, reflect.Map:
		return "items"
	default:
		return ""
	}
}
