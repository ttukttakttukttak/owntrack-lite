package proof

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/binary"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"
)

// DefaultTSAURLs lists free, public, standard RFC 3161 Time Stamping Authorities (tried in order).
var DefaultTSAURLs = []string{
	"http://timestamp.digicert.com",
	"http://timestamp.sectigo.com",
	"https://freetsa.org/tsr",
}

var oidSHA256 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}

type algorithmIdentifier struct {
	Algorithm  asn1.ObjectIdentifier
	Parameters asn1.RawValue `asn1:"optional"`
}

type messageImprint struct {
	HashAlgorithm algorithmIdentifier
	HashedMessage []byte
}

type timeStampReq struct {
	Version        int
	MessageImprint messageImprint
	Nonce          *big.Int `asn1:"optional"`
	CertReq        bool     `asn1:"optional"`
}

type pkiStatusInfo struct {
	Status int
}

type timeStampRespHeader struct {
	Status         pkiStatusInfo
	TimeStampToken asn1.RawValue `asn1:"optional"`
}

// BuildTSQ builds a standard RFC 3161 TimeStampReq DER payload for a 32-byte SHA-256 digest.
func BuildTSQ(digest [32]byte) ([]byte, error) {
	var nonceBuf [8]byte
	if _, err := rand.Read(nonceBuf[:]); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	// Ensure positive 63-bit nonce
	nonceVal := binary.BigEndian.Uint64(nonceBuf[:]) & ((1 << 63) - 1)
	if nonceVal == 0 {
		nonceVal = 1
	}

	req := timeStampReq{
		Version: 1,
		MessageImprint: messageImprint{
			HashAlgorithm: algorithmIdentifier{
				Algorithm:  oidSHA256,
				Parameters: asn1.NullRawValue,
			},
			HashedMessage: digest[:],
		},
		Nonce:   new(big.Int).SetUint64(nonceVal),
		CertReq: true,
	}
	return asn1.Marshal(req)
}

// ValidateTSR checks that raw bytes are a granted RFC 3161 TimeStampResp containing our exact SHA-256 digest.
func ValidateTSR(tsr []byte, expectedDigest [32]byte) error {
	if len(tsr) < 32 {
		return fmt.Errorf("tsr too short (%d bytes)", len(tsr))
	}
	var resp timeStampRespHeader
	if _, err := asn1.Unmarshal(tsr, &resp); err != nil {
		return fmt.Errorf("invalid tsr ASN.1: %w", err)
	}
	// RFC 3161: 0 = granted, 1 = grantedWithMods
	if resp.Status.Status != 0 && resp.Status.Status != 1 {
		return fmt.Errorf("tsa rejected request with PKIStatus=%d", resp.Status.Status)
	}
	if len(resp.TimeStampToken.FullBytes) == 0 {
		return fmt.Errorf("tsa response missing timeStampToken")
	}
	if !bytes.Contains(resp.TimeStampToken.FullBytes, expectedDigest[:]) {
		return fmt.Errorf("tsa token does not contain requested SHA-256 digest")
	}
	return nil
}

// RequestTimestamp sends ONLY the 32-byte SHA-256 digest (never raw data) to a free RFC 3161 TSA
// and returns the DER-encoded TimeStampResp (.tsr) along with the TSA URL that succeeded.
func RequestTimestamp(ctx context.Context, data []byte, customURL string) (tsr []byte, usedURL string, err error) {
	digest := sha256.Sum256(data)
	return RequestTimestampDigest(ctx, digest, customURL)
}

func RequestTimestampDigest(ctx context.Context, digest [32]byte, customURL string) (tsr []byte, usedURL string, err error) {
	tsq, err := BuildTSQ(digest)
	if err != nil {
		return nil, "", err
	}

	var urls []string
	if u := strings.TrimSpace(customURL); u != "" {
		urls = append(urls, u)
	}
	for _, u := range DefaultTSAURLs {
		if u != strings.TrimSpace(customURL) {
			urls = append(urls, u)
		}
	}

	client := &http.Client{Timeout: 12 * time.Second}
	var lastErr error

	for _, u := range urls {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(tsq))
		if reqErr != nil {
			lastErr = reqErr
			continue
		}
		req.Header.Set("Content-Type", "application/timestamp-query")
		req.Header.Set("Accept", "application/timestamp-reply")
		req.Header.Set("User-Agent", "OwnTrack-Lite-RFC3161/1.0")

		resp, doErr := client.Do(req)
		if doErr != nil {
			lastErr = fmt.Errorf("%s: %w", u, doErr)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body.Close()
		if readErr != nil {
			lastErr = fmt.Errorf("%s read: %w", u, readErr)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("%s status %d", u, resp.StatusCode)
			continue
		}
		if valErr := ValidateTSR(body, digest); valErr != nil {
			lastErr = fmt.Errorf("%s validate: %w", u, valErr)
			continue
		}
		return body, u, nil
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("no TSA URL configured")
	}
	return nil, "", lastErr
}
