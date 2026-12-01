package docuseal

// Config holds the DocuSeal settings. Host is docuseal.com, docuseal.eu or the domain of an on-premises
// installation; the URLs are derived from it.
type Config struct {
	APIKey            string
	UserEmail         string
	Host              string
	WebhookSecret     string
	WebhookHMACSecret string
}

// IsCloud reports whether the host is one of the DocuSeal clouds rather than an on-premises installation.
func (c Config) IsCloud() bool {
	return c.Host == "docuseal.com" || c.Host == "docuseal.eu"
}

// APIURL is https://api.<host> for the clouds and https://<host>/api on premises.
func (c Config) APIURL() string {
	if c.IsCloud() {
		return "https://api." + c.Host
	}
	return "https://" + c.Host + "/api"
}

// EmbedHost is where the embedded builder and form are loaded from.
func (c Config) EmbedHost() string {
	if c.IsCloud() {
		return "cdn." + c.Host
	}
	return c.Host
}

// FormURL is the base URL of the signing form of a submitter.
func (c Config) FormURL() string {
	return "https://" + c.Host + "/s"
}

// TemplateFormURL is the base URL of the signing form of a template.
func (c Config) TemplateFormURL() string {
	return "https://" + c.Host + "/d"
}
