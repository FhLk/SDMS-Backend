package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/FhLk/SDMS-Backend/internal/model"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	sessionIssuer   = "sdms"
	sessionAudience = "sdms-api"
)

type sessionClaims struct {
	jwt.RegisteredClaims
	SchoolID uuid.UUID `json:"school_id"`
}
type identity struct {
	model.Session
	SchoolID uuid.UUID
}

// Keep permissions out of the JWT. CurrentUser loads them on each request.
func (s *Service) signSession(userID, sessionID, schoolID uuid.UUID, issuedAt, expiresAt time.Time) (string, error) {
	claims := sessionClaims{SchoolID: schoolID, RegisteredClaims: jwt.RegisteredClaims{
		Issuer:    sessionIssuer,
		Audience:  jwt.ClaimStrings{sessionAudience},
		Subject:   userID.String(),
		ID:        sessionID.String(),
		IssuedAt:  jwt.NewNumericDate(issuedAt),
		ExpiresAt: jwt.NewNumericDate(expiresAt),
	}}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.signingKey)
}

// verifySession returns the three nonzero fields that must match the same
// session row. The signature alone cannot establish that it is still active.
func (s *Service) verifySession(raw string) (identity, error) {
	var claims sessionClaims
	token, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) {
		return s.signingKey, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(sessionIssuer), jwt.WithAudience(sessionAudience),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithTimeFunc(s.now),
		jwt.WithStrictDecoding())
	if err != nil || !token.Valid || claims.IssuedAt == nil || claims.SchoolID == uuid.Nil {
		return identity{}, ErrUnauthenticated
	}
	userID, err := uuid.Parse(claims.Subject)
	if err != nil || userID == uuid.Nil {
		return identity{}, ErrUnauthenticated
	}
	sessionID, err := uuid.Parse(claims.ID)
	if err != nil || sessionID == uuid.Nil {
		return identity{}, ErrUnauthenticated
	}
	return identity{SchoolID: claims.SchoolID, Session: model.Session{
		IDModel:   model.IDModel{ID: sessionID},
		UserID:    userID,
		TokenHash: hashToken(raw),
	}}, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
