package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/joho/godotenv"

	"github.com/dayoxx/paysplit/internal/notify"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run ./cmd/mailtest you@example.com")
	}
	_ = godotenv.Load()
	port, user := os.Getenv("SMTP_PORT"), os.Getenv("SMTP_USER")
	if port == "" {
		port = "587"
	}
	if user == "" {
		user = "emailapikey"
	}
	s := &notify.SMTPSender{
		Host: os.Getenv("SMTP_HOST"), Port: port, User: user,
		Password: os.Getenv("SMTP_PASSWORD"), From: os.Getenv("SMTP_FROM"),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := s.Send(ctx, os.Args[1], "PaySplit test email", "If you can read this, PaySplit can send email."); err != nil {
		log.Fatal(err)
	}
	fmt.Println("sent")
}
