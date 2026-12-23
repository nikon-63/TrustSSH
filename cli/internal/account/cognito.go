package account

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
)

type accountDetails struct {
	Subject               string
	Email                 string
	Username              string
	EmailStatus           string
	Principals            []string
	PrincipalsUnavailable bool
}

func newCognitoClient(region string) *cognitoidentityprovider.Client {
	return cognitoidentityprovider.New(cognitoidentityprovider.Options{
		Region:      region,
		Credentials: aws.AnonymousCredentials{},
		HTTPClient:  &http.Client{Timeout: 10 * time.Second},
	})
}

func getAccountDetails(ctx context.Context, client *cognitoidentityprovider.Client, accessToken string) (accountDetails, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	result, err := client.GetUser(ctx, &cognitoidentityprovider.GetUserInput{
		AccessToken: aws.String(accessToken),
	})
	if err != nil {
		return accountDetails{}, err
	}

	details := accountDetails{
		Username:    aws.ToString(result.Username),
		EmailStatus: "Unavailable",
	}
	for _, attribute := range result.UserAttributes {
		value := aws.ToString(attribute.Value)
		switch aws.ToString(attribute.Name) {
		case "sub":
			details.Subject = value
		case "email":
			details.Email = value
		case "email_verified":
			switch value {
			case "true":
				details.EmailStatus = "Verified"
			case "false":
				details.EmailStatus = "Unverified"
			}
		}
	}
	if details.Subject == "" {
		return accountDetails{}, errors.New("Cognito account response is missing the user subject")
	}
	if details.Email == "" {
		details.EmailStatus = "Unavailable"
	}
	return details, nil
}
