package handlers

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

// requestTestSuite checks decodeJSON: the body limit, the JSON errors and the
// messages of the validation rules, as the client reads them.
type requestTestSuite struct {
	suite.Suite
}

func TestRequestTestSuite(t *testing.T) {
	suite.Run(t, new(requestTestSuite))
}

type signUpRequest struct {
	Email    string   `json:"email" validate:"required,email"`
	Password string   `json:"password" validate:"required,min=8,max=64"`
	Age      int      `json:"age" validate:"omitempty,min=18,max=130"`
	Plan     string   `json:"plan" validate:"omitempty,oneof=free pro"`
	Tags     []string `json:"tags" validate:"max=2"`
	Code     string   `json:"code" validate:"omitempty,len=6"`
	Site     string   `json:"site" validate:"omitempty,url"`
	Ref      string   `json:"ref" validate:"omitempty,uuid"`
	Nick     string   `validate:"omitempty,alpha"`
	Admin    bool     `json:"admin"`
}

func (suite *requestTestSuite) decode(body string, dst any) error {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	return decodeJSON(httptest.NewRecorder(), req, dst)
}

func (suite *requestTestSuite) Test_GivenValidBody_WhenDecode_ThenFillTheRequest() {
	var req signUpRequest

	err := suite.decode(`{"email":"a@b.com","password":"Pass1234","unknown":"ignored"}`, &req)

	suite.Require().NoError(err)
	suite.Equal("a@b.com", req.Email)
	suite.Equal("Pass1234", req.Password)
}

func (suite *requestTestSuite) Test_GivenInvalidFields_WhenDecode_ThenEachRuleHasItsMessage() {
	cases := map[string]string{
		`{"password":"Pass1234"}`:                                          "email is required",
		`{"email":"nope","password":"Pass1234"}`:                           "email must be a valid email",
		`{"email":"a@b.com","password":"short"}`:                           "password must have at least 8 characters",
		`{"email":"a@b.com","password":"` + strings.Repeat("a", 65) + `"}`: "password must have at most 64 characters",
		`{"email":"a@b.com","password":"Pass1234","age":17}`:               "age must be at least 18",
		`{"email":"a@b.com","password":"Pass1234","age":131}`:              "age must be at most 130",
		`{"email":"a@b.com","password":"Pass1234","plan":"gold"}`:          "plan must be one of: free, pro",
		`{"email":"a@b.com","password":"Pass1234","tags":["a","b","c"]}`:   "tags must have at most 2 items",
		`{"email":"a@b.com","password":"Pass1234","code":"123"}`:           "code must have exactly 6 characters",
		`{"email":"a@b.com","password":"Pass1234","site":"nope"}`:          "site must be a valid URL",
		`{"email":"a@b.com","password":"Pass1234","ref":"nope"}`:           "ref must be a valid UUID",
		`{"email":"a@b.com","password":"Pass1234","Nick":"a1"}`:            "Nick failed the alpha rule",
		`{}`: "email is required; password is required",
	}

	for body, want := range cases {
		var req signUpRequest
		suite.EqualError(suite.decode(body, &req), want, body)
	}
}

func (suite *requestTestSuite) Test_GivenAFieldWithoutJSONName_WhenInvalid_ThenTheMessageHasItsGoName() {
	var req struct {
		Secret string `json:"-" validate:"required"`
	}

	suite.EqualError(suite.decode(`{}`, &req), "Secret is required")
}

func (suite *requestTestSuite) Test_GivenMalformedBody_WhenDecode_ThenInvalidBody() {
	cases := map[string]string{
		`{"email":`:              "invalid JSON body: malformed JSON",
		`{"email" "a"}`:          "invalid JSON body: malformed JSON",
		`{"email":42}`:           "invalid JSON body: email must be a string",
		`{"age":"18"}`:           "invalid JSON body: age must be a number",
		`{"tags":"a"}`:           "invalid JSON body: tags must be an array",
		`{"admin":"yes"}`:        "invalid JSON body: admin must be a boolean",
		`[1,2]`:                  "invalid JSON body: the body must be an object",
		`{"email":"a@b.com"} {}`: "invalid JSON body: unexpected data after the JSON value",
	}

	for body, want := range cases {
		var req signUpRequest
		err := suite.decode(body, &req)

		suite.EqualError(err, want, body)
		suite.ErrorIs(err, ErrInvalidBody, body)
	}
}

func (suite *requestTestSuite) Test_GivenEmptyBody_WhenDecode_ThenErrEmptyBody() {
	var req signUpRequest

	suite.ErrorIs(suite.decode("", &req), ErrEmptyBody)
}

func (suite *requestTestSuite) Test_GivenBodyOverTheLimit_WhenDecodeAndRespond_ThenRequestEntityTooLarge() {
	for name, body := range map[string]string{
		"one big value":         `{"email":"` + strings.Repeat("a", maxBodyBytes) + `"}`,
		"data after the object": `{"email":"a@b.com"}` + strings.Repeat(" ", maxBodyBytes),
	} {
		var req signUpRequest
		err := suite.decode(body, &req)
		suite.ErrorIs(err, ErrBodyTooLarge, name)

		rec := httptest.NewRecorder()
		RespondValidationError(rec, err)
		suite.Equal(http.StatusRequestEntityTooLarge, rec.Code, name)
		suite.Contains(rec.Body.String(), `"code":"BODY_TOO_LARGE"`, name)
	}
}

func (suite *requestTestSuite) Test_GivenBodyAtTheLimit_WhenDecode_ThenItIsRead() {
	value := strings.Repeat("a", maxBodyBytes-len(`{"email":""}`))
	var req struct {
		Email string `json:"email"`
	}

	suite.NoError(suite.decode(`{"email":"`+value+`"}`, &req))
	suite.Len(req.Email, len(value))
}

func (suite *requestTestSuite) Test_GivenANonStructDestination_WhenDecode_ThenItIsNotValidated() {
	var ids []int

	suite.NoError(suite.decode(`[1,2]`, &ids))
	suite.Equal([]int{1, 2}, ids)
}

func (suite *requestTestSuite) Test_GivenValidationError_WhenRespond_ThenBadRequest() {
	rec := httptest.NewRecorder()

	RespondValidationError(rec, errors.New("email is required"))

	suite.Equal(http.StatusBadRequest, rec.Code)
	suite.Equal("application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	suite.JSONEq(`{"error":{"code":"VALIDATION_ERROR","message":"email is required"}}`, rec.Body.String())
	suite.True(bytes.HasSuffix(rec.Body.Bytes(), []byte("\n")))
}
