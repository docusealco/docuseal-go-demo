package docuseal

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const tokenLifetime = 5 * time.Hour

// BuilderToken lets the embedded builder edit one template on behalf of an account.
func (c *Client) BuilderToken(accountEmail string, templateID int64) (string, error) {
	return c.signToken(jwt.MapClaims{
		"user_email":        c.cfg.UserEmail,
		"integration_email": accountEmail,
		"template_id":       templateID,
	})
}

// DocumentPreviewToken shows the form of a signer in preview mode.
func (c *Client) DocumentPreviewToken(submitterSlug string) (string, error) {
	return c.signToken(jwt.MapClaims{"slug": submitterSlug, "preview": true})
}

// TemplatePreviewToken opens the signing form of a template in dry-run mode as one party.
func (c *Client) TemplatePreviewToken(templateSlug, role string) (string, error) {
	return c.signToken(jwt.MapClaims{"slug": templateSlug, "role": role, "dry_run": true})
}

func (c *Client) signToken(claims jwt.MapClaims) (string, error) {
	if !c.Configured() {
		return "", &Error{Op: "sign token", Err: errors.New("DOCUSEAL_API_KEY and DOCUSEAL_USER_EMAIL are not set")}
	}

	claims["exp"] = c.now().Add(tokenLifetime).Unix()

	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(c.cfg.APIKey))
	if err != nil {
		return "", &Error{Op: "sign token", Err: err}
	}

	return token, nil
}
