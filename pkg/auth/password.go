package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Passwords are kept as argon2id hashes in the PHC format, with OWASP's parameters: 19 MiB,
// 2 passes, 1 lane. The hash says its parameters, so they can be raised: a hash made with
// others is made again at the next sign-in (needsRehash).
const (
	argonMemory  = 19 * 1024
	argonTime    = 2
	argonThreads = 1
	argonKeySize = 32
	argonSalt    = 16

	// MinPasswordLength is in characters; at most maxPasswordBytes, which bounds the work
	MinPasswordLength = 10
	maxPasswordBytes  = 1024
)

var errWeakPassword = fmt.Errorf("a password has %d characters at least, and %d bytes at most", MinPasswordLength, maxPasswordBytes)

// CheckPasswordRules tells whether a password may be chosen
func CheckPasswordRules(password string) error {
	if utf8.RuneCountInString(password) < MinPasswordLength || len(password) > maxPasswordBytes {
		return errWeakPassword
	}
	return nil
}

// hashing bounds the hashes made at once: each takes 19 MiB
var hashing = make(chan struct{}, 2)

func argon(password []byte, salt []byte, time uint32, memory uint32, threads uint8, size uint32) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey(password, salt, time, memory, threads, size)
}

// HashPassword returns the argon2id hash of a password, in the PHC format
func HashPassword(password string) (string, error) {
	if err := CheckPasswordRules(password); err != nil {
		return "", err
	}
	salt := make([]byte, argonSalt)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeySize)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// phc is a hash in the PHC format, read
type phc struct {
	memory, time uint32
	threads      uint8
	salt, key    []byte
}

var errNotArgon2id = errors.New("not an argon2id hash ($argon2id$v=19$m=…,t=…,p=…$salt$hash)")

// ParsePasswordHash reads an argon2id hash in the PHC format
func ParsePasswordHash(hash string) (phc, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return phc{}, errNotArgon2id
	}
	var p phc
	var threads uint32
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.time, &threads); err != nil ||
		p.memory < 8*1024 || p.memory > 1024*1024 || p.time < 1 || p.time > 16 || threads < 1 || threads > 16 {
		return phc{}, errNotArgon2id
	}
	p.threads = uint8(threads)
	var err error
	if p.salt, err = base64.RawStdEncoding.DecodeString(parts[4]); err != nil || len(p.salt) < 8 {
		return phc{}, errNotArgon2id
	}
	if p.key, err = base64.RawStdEncoding.DecodeString(parts[5]); err != nil || len(p.key) < 16 || len(p.key) > 64 {
		return phc{}, errNotArgon2id
	}
	return p, nil
}

// checkPassword tells whether password is the one of hash
func checkPassword(hash string, password string) bool {
	p, err := ParsePasswordHash(hash)
	if err != nil || len(password) > maxPasswordBytes {
		return false
	}
	key := argon([]byte(password), p.salt, p.time, p.memory, p.threads, uint32(len(p.key)))
	return subtle.ConstantTimeCompare(key, p.key) == 1
}

// needsRehash tells whether a hash was made with other parameters than Polo's now
func needsRehash(hash string) bool {
	p, err := ParsePasswordHash(hash)
	return err != nil || p.memory != argonMemory || p.time != argonTime || p.threads != argonThreads || len(p.key) != argonKeySize
}

var (
	dummyOnce sync.Once
	dummy     string
)

// dummyCheck takes the time of a password checked, for a name nobody has: the answer must not
// tell which names exist
func dummyCheck(password string) {
	dummyOnce.Do(func() { dummy, _ = HashPassword("a password nobody has, ever") })
	checkPassword(dummy, password)
}
