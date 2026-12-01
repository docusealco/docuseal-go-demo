package docuseal

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const webhookTolerance = 5 * time.Minute

// VerifyWebhook checks every secret that is configured: the X-Webhook-Secret header, and the
// X-Docuseal-Signature header, which is "<timestamp>.<hex HMAC-SHA256 of "<timestamp>.<body>">". With no secret
// configured every request is accepted.
func (c *Client) VerifyWebhook(header http.Header, body []byte) bool {
	if secret := c.cfg.WebhookSecret; secret != "" {
		if subtle.ConstantTimeCompare([]byte(header.Get("X-Webhook-Secret")), []byte(secret)) != 1 {
			return false
		}
	}

	if secret := c.cfg.WebhookHMACSecret; secret != "" {
		timestamp, signature, ok := strings.Cut(header.Get("X-Docuseal-Signature"), ".")
		if !ok {
			return false
		}

		// ParseUint accepts decimal digits only: no sign, no exponent, no spaces.
		seconds, err := strconv.ParseUint(timestamp, 10, 63)
		if err != nil || c.now().Sub(time.Unix(int64(seconds), 0)).Abs() > webhookTolerance {
			return false
		}

		received, err := hex.DecodeString(signature)
		if err != nil {
			return false
		}

		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(timestamp + "."))
		mac.Write(body)

		if !hmac.Equal(received, mac.Sum(nil)) {
			return false
		}
	}

	return true
}
