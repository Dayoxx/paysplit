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
	sender, err := notify.NewSender(notify.Settings{
		Transport: os.Getenv("EMAIL_TRANSPORT"), Host: os.Getenv("SMTP_HOST"), Port: os.Getenv("SMTP_PORT"),
		User: os.Getenv("SMTP_USER"), Password: os.Getenv("SMTP_PASSWORD"),
		From: os.Getenv("SMTP_FROM"), APIURL: os.Getenv("ZEPTOMAIL_API_URL"),
	})
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := sender.Send(ctx, os.Args[1], "PaySplit test email", "If you can read this, PaySplit can send email. courtsey enoch adesiji"); err != nil {
		log.Fatal(err)
	}
	fmt.Println("sent")
}
