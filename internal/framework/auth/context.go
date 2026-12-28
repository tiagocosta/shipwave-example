package auth

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

// contextKey is the type of the context keys of the authentication: only this
// package can set or read them, so no other code can fake an authenticated
// user.
type contextKey int

const (
	userKey contextKey = iota
	tokenKey
	sessionIDKey
)

// WithAuthentication returns ctx with the authenticated user, its raw access
// token and its session (nil for a token without one). The authentication of
// each protocol calls it (the HTTP auth middleware, the gRPC authenticator);
// tests call it to build the context of an authenticated call.
func WithAuthentication(ctx context.Context, user *domain.User, rawToken string, sessionID *uuid.UUID) context.Context {
	ctx = context.WithValue(ctx, userKey, user)
	ctx = context.WithValue(ctx, tokenKey, rawToken)
	if sessionID != nil {
		ctx = context.WithValue(ctx, sessionIDKey, *sessionID)
	}
	return ctx
}

// LogAttrs are the ids of the user and its session (nil for a token without
// one) in the logs: ids, never the e-mail or the name. The authentication of
// each protocol adds them to the log scope of the call (logx.Add), so its
// records say who made it.
func LogAttrs(user *domain.User, sessionID *uuid.UUID) []slog.Attr {
	attrs := []slog.Attr{slog.Any("user_id", user.ID)}
	if sessionID != nil {
		attrs = append(attrs, slog.String("session_id", sessionID.String()))
	}
	return attrs
}

// GetAuthenticatedUser returns the authenticated user of the call, or
// domain.ErrUnauthorized when the call was not authenticated.
func GetAuthenticatedUser(ctx context.Context) (*domain.User, error) {
	user, ok := ctx.Value(userKey).(*domain.User)
	if !ok || user == nil {
		return nil, domain.ErrUnauthorized
	}
	return user, nil
}

// GetAuthenticatedToken returns the raw access token of the call.
func GetAuthenticatedToken(ctx context.Context) (string, error) {
	rawToken, ok := ctx.Value(tokenKey).(string)
	if !ok || rawToken == "" {
		return "", domain.ErrUnauthorized
	}
	return rawToken, nil
}

// GetAuthenticatedSessionID returns the session of the access token.
func GetAuthenticatedSessionID(ctx context.Context) (uuid.UUID, error) {
	sessionID, ok := ctx.Value(sessionIDKey).(uuid.UUID)
	if !ok || sessionID == uuid.Nil {
		return uuid.Nil, domain.ErrUnauthorized
	}
	return sessionID, nil
}

// IsInvalidAuthentication reports whether err, from validating an access
// token, means the token does not authenticate anyone: unknown, expired or
// revoked, or its user was deleted. Any other error, such as the database
// being down, is a failure of the server, not of the client.
func IsInvalidAuthentication(err error) bool {
	return errors.Is(err, domain.ErrTokenNotFound) ||
		errors.Is(err, domain.ErrTokenExpired) ||
		errors.Is(err, domain.ErrTokenRevoked) ||
		errors.Is(err, domain.ErrNotFound)
}
