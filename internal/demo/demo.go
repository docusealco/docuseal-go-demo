// Package demo lists the demo accounts that the seed command creates and the login page offers.
package demo

// Password is the password of every demo account.
const Password = "password"

// Account is a demo account as the login page lists it.
type Account struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Accounts are the demo accounts.
var Accounts = []Account{
	{Name: "Northside Tech Meetups", Email: "northside@example.com"},
	{Name: "Lakeshore Running Club", Email: "lakeshore@example.com"},
	{Name: "Summit Events Co", Email: "summit@example.com"},
}

// Emails returns the emails of the demo accounts.
func Emails() []string {
	emails := make([]string, len(Accounts))
	for i, account := range Accounts {
		emails[i] = account.Email
	}

	return emails
}
