package otp

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// Purpose distinguishes registration OTP from login OTP.
// Even when both accept the same fixed development code, purposes must stay separate.
type Purpose string

const (
	PurposeRegistration Purpose = "registration"
	PurposeLogin        Purpose = "login"
)

var (
	// ErrInvalidOTP is returned when the submitted code does not match.
	ErrInvalidOTP = errors.New("invalid otp")
	// ErrOTPNotIssued is returned when verify is called without a matching issued OTP purpose.
	ErrOTPNotIssued = errors.New("otp not issued")
	// ErrUnsupportedPurpose is returned for unknown OTP purposes.
	ErrUnsupportedPurpose = errors.New("unsupported otp purpose")
)

// Provider issues and verifies phone OTPs.
// Development uses a fixed code and does not send SMS.
// A future SMS-backed implementation can satisfy this interface without changing callers.
type Provider interface {
	// Issue prepares an OTP for the given phone and purpose.
	// In development this records that a registration/login OTP was requested; no SMS is sent.
	Issue(ctx context.Context, phone, countryCode string, purpose Purpose) error

	// Verify checks the submitted OTP for the given phone and purpose.
	Verify(ctx context.Context, phone, countryCode, code string, purpose Purpose) error
}

type challengeKey struct {
	phone       string
	countryCode string
	purpose     Purpose
}

// FixedProvider verifies against a configured development OTP and never sends SMS.
// Issued OTPs are purpose-scoped so a registration challenge cannot satisfy login verification.
type FixedProvider struct {
	code    string
	mu      sync.Mutex
	pending map[challengeKey]struct{}
}

// NewFixedProvider creates a development OTP provider.
func NewFixedProvider(code string) *FixedProvider {
	return &FixedProvider{
		code:    code,
		pending: make(map[challengeKey]struct{}),
	}
}

// Issue prepares a fixed development OTP for the given purpose. SMS delivery is skipped.
func (p *FixedProvider) Issue(_ context.Context, phone, countryCode string, purpose Purpose) error {
	if err := validatePurpose(purpose); err != nil {
		return err
	}
	// Ready for a future SMS gateway: replace this with provider.Send(...).
	p.mu.Lock()
	p.pending[challengeKey{phone: phone, countryCode: countryCode, purpose: purpose}] = struct{}{}
	p.mu.Unlock()
	return nil
}

// Verify accepts the fixed development OTP only for a previously issued purpose.
func (p *FixedProvider) Verify(_ context.Context, phone, countryCode, code string, purpose Purpose) error {
	if err := validatePurpose(purpose); err != nil {
		return err
	}

	key := challengeKey{phone: phone, countryCode: countryCode, purpose: purpose}

	p.mu.Lock()
	_, issued := p.pending[key]
	p.mu.Unlock()
	if !issued {
		return ErrOTPNotIssued
	}
	if code != p.code {
		return ErrInvalidOTP
	}

	p.mu.Lock()
	delete(p.pending, key)
	p.mu.Unlock()
	return nil
}

func validatePurpose(purpose Purpose) error {
	switch purpose {
	case PurposeRegistration, PurposeLogin:
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrUnsupportedPurpose, purpose)
	}
}
