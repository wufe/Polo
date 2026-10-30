package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var errBadCookie = errors.New("invalid or expired cookie")

// sign encodes v as payload.signature (HMAC-SHA256)
func sign(secret []byte, v interface{}) (string, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// peek decodes a value written by sign into v, without checking its signature: what it says
// is a claim, until verify confirms it
func peek(value string, v interface{}) error {
	encodedPayload, _, found := strings.Cut(value, ".")
	if !found {
		return errBadCookie
	}
	payload, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return errBadCookie
	}
	return json.Unmarshal(payload, v)
}

// verify decodes a value written by sign into v, checking its signature
func verify(secret []byte, value string, v interface{}) error {
	encodedPayload, encodedSignature, found := strings.Cut(value, ".")
	if !found {
		return errBadCookie
	}
	payload, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return errBadCookie
	}
	signature, err := base64.RawURLEncoding.DecodeString(encodedSignature)
	if err != nil {
		return errBadCookie
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(payload)
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return errBadCookie
	}
	return json.Unmarshal(payload, v)
}

func expired(unix int64) bool {
	return unix != 0 && time.Now().Unix() > unix
}
