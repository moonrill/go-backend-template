package auth

import "context"

// Mailer receives the raw one-use token only for delivery. Never log it.
type Mailer interface {
	Send(context.Context, string, string, string) error
}

type Repository interface {
	Account(context.Context, string) (Account, error)
	CurrentHash(context.Context, string) (string, error)
	Start(context.Context, Account, []byte, Device, string) (Identity, error)
	Rotate(context.Context, []byte, []byte) (Identity, error)
	Resolve(context.Context, string, string) (Identity, error)
	Revoke(context.Context, Identity, bool) error
	Sessions(context.Context, Identity, string, string) ([]Session, error)
	Factor(context.Context, Identity, string, string) (string, error)
	Flow(context.Context, []byte, bool) error
	External(context.Context, ExternalUser, Identity) (Account, error)
	Change(context.Context, Account, string) error
	Issue(context.Context, string, string, []byte, []byte) (bool, error)
	Consume(context.Context, string, []byte, string) error
}
