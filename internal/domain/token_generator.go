package domain

type TokenGenerator interface {
	Generate() (raw string, hash string, err error)
	Hash(rawToken string) string
}
