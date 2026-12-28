package domain

import (
	"context"
	"net/mail"
	"strings"
	"time"
	"unicode"
)

var ErrUserNotFound = NewError(ErrNotFound, CodeNotFound, "user not found")

var (
	ErrFirstNameEmpty = NewError(ErrInvalid, CodeInvalidInput, "first name should not be empty")
	ErrLastNameEmpty  = NewError(ErrInvalid, CodeInvalidInput, "last name should not be empty")
	ErrEmailEmpty     = NewError(ErrInvalid, CodeInvalidInput, "email should not be empty")
	ErrEmailInvalid   = NewError(ErrInvalid, CodeInvalidInput, "email is not a valid address")
)

var (
	ErrPasswordTooShort           = NewError(ErrInvalid, CodeInvalidInput, "password must be at least 8 characters long")
	ErrPasswordNoNumber           = NewError(ErrInvalid, CodeInvalidInput, "password must contain at least one number")
	ErrPasswordNoUpper            = NewError(ErrInvalid, CodeInvalidInput, "password must contain at least one uppercase letter")
	ErrPasswordNoSpecialCharacter = NewError(ErrInvalid, CodeInvalidInput, "password must contain at least one special character")
)

var (
	ErrUserInactive      = NewError(ErrForbidden, "ACCOUNT_INACTIVE", "please activate your account before continuing")
	ErrUserAlreadyActive = NewError(ErrConflict, "ACCOUNT_ALREADY_ACTIVE", "user account is already active")
	// ErrUserBlocked: an admin blocked the account (User.Block).
	ErrUserBlocked = NewError(ErrForbidden, "ACCOUNT_BLOCKED", "your account is blocked")
	// ErrEmailAlreadyInUse: another account has the e-mail.
	ErrEmailAlreadyInUse = NewError(ErrConflict, "EMAIL_ALREADY_IN_USE", "email already in use")
)

type User struct {
	ID        uint
	FirstName string
	LastName  string
	Email     string
	Active    bool
	Password  string
	// BlockedAt is when an admin blocked the user, nil when it is not
	// blocked. A blocked user cannot sign in nor use a session, and gets no
	// e-mail, whether its account is active or not: being blocked is not
	// being inactive, which the user ends by confirming its e-mail.
	BlockedAt *time.Time
	// Roles are the roles of the user, none for a regular user. Only
	// UserRepository.GrantRole and RevokeRole change them: Create and Update
	// leave them as they are in the database.
	Roles     []Role
	CreatedAt time.Time
	UpdatedAt time.Time
}

type UserRepository interface {
	FindAll(ctx context.Context, params PaginationParams) (*PaginatedResult[User], error)
	FindById(ctx context.Context, id uint) (*User, error)
	FindByEmail(ctx context.Context, email string) (*User, error)
	Update(ctx context.Context, user *User) error
	Delete(ctx context.Context, id uint) error
	Create(ctx context.Context, user *User) (uint, error)
	// GrantRole gives role to the user; granting a role it has already is
	// no error. ErrUserNotFound when there is no such user.
	GrantRole(ctx context.Context, userID uint, role Role) error
	// RevokeRole takes role from the user; revoking a role it does not have
	// is no error.
	RevokeRole(ctx context.Context, userID uint, role Role) error
	// LockUsers locks the users of ids until the transaction of ctx ends, in
	// the order of their ids, so two transactions locking the same users do
	// not deadlock: another transaction locking one of them waits. An id
	// without a user is no error. Call it inside a transaction.
	LockUsers(ctx context.Context, ids ...uint) error
}

func NewUser(firstName, lastName, email, rawPassword string, passwordHasher PasswordHasher) (*User, error) {
	now := time.Now()
	user := User{
		FirstName: firstName,
		LastName:  lastName,
		Email:     NormalizeEmail(email),
		CreatedAt: now,
		UpdatedAt: now,
	}

	if err := user.Validate(); err != nil {
		return nil, err
	}

	if err := user.SetPassword(rawPassword, passwordHasher); err != nil {
		return nil, err
	}

	return &user, nil

}

// NormalizeEmail returns the canonical form of an e-mail address: trimmed and
// lowercased. Use it everywhere an e-mail is stored or looked up, so that
// "John@Example.com" and "john@example.com" are the same account.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func (u *User) Update(firstName, lastName string) {
	u.FirstName = firstName
	u.LastName = lastName
	u.UpdatedAt = time.Now()
}

func (u *User) IsActive() bool {
	return u.Active
}

func (u *User) Activate() error {
	if u.IsActive() {
		return ErrUserAlreadyActive
	}
	u.Active = true
	u.UpdatedAt = time.Now()

	return nil
}

// IsBlocked tells whether an admin blocked the user.
func (u *User) IsBlocked() bool {
	return u.BlockedAt != nil
}

// Block blocks the user at at; a blocked user stays blocked since the first
// time.
func (u *User) Block(at time.Time) {
	if u.IsBlocked() {
		return
	}
	u.BlockedAt = &at
	u.UpdatedAt = at
}

// Unblock lets the user in again; it is no error when it is not blocked.
func (u *User) Unblock() {
	if !u.IsBlocked() {
		return
	}
	u.BlockedAt = nil
	u.UpdatedAt = time.Now()
}

// CheckAccess tells whether the user may sign in and use its sessions:
// ErrUserBlocked when it is blocked, ErrUserInactive when it has not
// confirmed its e-mail yet, nil otherwise.
func (u *User) CheckAccess() error {
	if u.IsBlocked() {
		return ErrUserBlocked
	}
	if !u.IsActive() {
		return ErrUserInactive
	}
	return nil
}

func (u *User) Validate() error {
	err := u.checkFirstNameConstraints()
	if err != nil {
		return err
	}
	err = u.checkLastNameConstraints()
	if err != nil {
		return err
	}
	err = u.checkEmailConstraints()
	if err != nil {
		return err
	}

	return nil
}

func (u *User) checkFirstNameConstraints() error {
	if strings.TrimSpace(u.FirstName) == "" {
		return ErrFirstNameEmpty
	}
	return nil
}

func (u *User) checkLastNameConstraints() error {
	if strings.TrimSpace(u.LastName) == "" {
		return ErrLastNameEmpty
	}
	return nil
}

func (u *User) checkEmailConstraints() error {
	if strings.TrimSpace(u.Email) == "" {
		return ErrEmailEmpty
	}
	if !isValidEmail(u.Email) {
		return ErrEmailInvalid
	}
	return nil
}

// isValidEmail accepts a bare address such as "john@example.com". A display
// name ("John <john@example.com>") is refused, and so is a domain without a
// dot ("john@localhost"), which cannot receive e-mail on the internet.
func isValidEmail(email string) bool {
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return false
	}

	at := strings.LastIndex(email, "@")
	host := email[at+1:]
	return strings.Contains(host, ".") && !strings.HasPrefix(host, ".") && !strings.HasSuffix(host, ".")
}

func (u *User) SetPassword(rawPassword string, passwordHasher PasswordHasher) error {
	if err := validatePassword(rawPassword); err != nil {
		return err
	}

	hash, err := passwordHasher.Hash(rawPassword)
	if err != nil {
		return err
	}

	u.Password = hash
	return nil
}

func validatePassword(rawPassword string) error {
	if len(rawPassword) < 8 {
		return ErrPasswordTooShort
	}

	var hasUpper, hasNumber, hasPunct bool
	for _, ch := range rawPassword {
		switch {
		case unicode.IsUpper(ch):
			hasUpper = true
		case unicode.IsNumber(ch):
			hasNumber = true
		case unicode.IsPunct(ch):
			hasPunct = true
		}
	}

	if !hasUpper {
		return ErrPasswordNoUpper
	}
	if !hasNumber {
		return ErrPasswordNoNumber
	}
	if !hasPunct {
		return ErrPasswordNoSpecialCharacter
	}

	return nil
}
