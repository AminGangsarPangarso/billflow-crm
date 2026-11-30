package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"billflow/backend/internal/domain"
	"billflow/backend/internal/infrastructure/database"
	"billflow/backend/internal/infrastructure/security"
	"billflow/backend/internal/usecase/auth"

	"golang.org/x/term"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	name, email, password, err := readCredentials()
	if err != nil {
		return err
	}
	defer clear(password)

	dbCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pool, err := database.Open(dbCtx, databaseURL)
	if err != nil {
		return errors.New("could not configure database connection")
	}
	defer pool.Close()

	user, err := auth.BootstrapAdmin(dbCtx, database.NewUsers(pool), security.Argon2id{}, name, email, password)
	switch {
	case errors.Is(err, domain.ErrAdminExists):
		fmt.Println("An admin already exists.")
		return nil
	case errors.Is(err, domain.ErrEmailTaken):
		return errors.New("that email already belongs to a user")
	case errors.Is(err, auth.ErrInvalidInput):
		return errors.New("enter a valid name and email and a password of at least 15 characters and at most 1024 bytes")
	case err != nil:
		return errors.New("could not create admin; check database connectivity and migration version")
	default:
		fmt.Printf("Created initial admin with ID %d.\n", user.ID)
		return nil
	}
}

func readCredentials() (name string, email string, password []byte, err error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", "", nil, errors.New("an interactive terminal is required")
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", "", nil, errors.New("could not configure terminal")
	}
	defer term.Restore(fd, state)

	terminal := term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{Reader: os.Stdin, Writer: os.Stderr}, "Admin name: ")
	name, err = terminal.ReadLine()
	if err != nil {
		return "", "", nil, errors.New("could not read admin name")
	}
	terminal.SetPrompt("Admin email: ")
	email, err = terminal.ReadLine()
	if err != nil {
		return "", "", nil, errors.New("could not read admin email")
	}
	first, err := terminal.ReadPassword("Password: ")
	if err != nil {
		return "", "", nil, errors.New("could not read password")
	}
	second, err := terminal.ReadPassword("Confirm password: ")
	if err != nil {
		return "", "", nil, errors.New("could not read password confirmation")
	}
	password, confirmation := []byte(first), []byte(second)
	defer clear(confirmation)
	if !bytes.Equal(password, confirmation) {
		clear(password)
		return "", "", nil, errors.New("passwords do not match")
	}
	return name, email, password, nil
}
