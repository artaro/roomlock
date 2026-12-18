package consumer

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/artaro/roomlock/api/events"
)

// Email kinds stored in sent_emails.kind.
const (
	KindConfirmed = "booking_confirmed"
	KindCancelled = "booking_cancelled"
)

// Email is one message the email consumer sends.
type Email struct {
	EventID   string
	BookingID int64
	UserID    int64
	To        string
	Kind      string
	Subject   string
	Body      string
}

// Mailer sends an email inside the consumer's transaction. Only the
// Postgres fake can take part in it; spec 012 section 10 says what a real
// provider would need instead.
type Mailer interface {
	Send(ctx context.Context, tx pgx.Tx, e Email) error
}

// PostgresMailer is the fake mailbox: it writes sent_emails and sends nothing.
type PostgresMailer struct{}

// Send inserts the email into sent_emails.
func (PostgresMailer) Send(ctx context.Context, tx pgx.Tx, e Email) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO sent_emails (event_id, booking_id, user_id, to_address, kind, subject, body)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		e.EventID, e.BookingID, e.UserID, e.To, e.Kind, e.Subject, e.Body)
	return err
}

// errUserNotFound is R13's second skip case: retrying could never succeed.
var errUserNotFound = errors.New("user not found")

// EmailEffect returns the email consumer's effect: look up the recipient at
// processing time and send the event's email through m (R11).
func EmailEffect(m Mailer) Effect {
	return func(ctx context.Context, tx pgx.Tx, ev Event) error {
		var to string
		err := tx.QueryRow(ctx, `SELECT email FROM users WHERE id = $1`, ev.UserID).Scan(&to)
		if errors.Is(err, pgx.ErrNoRows) {
			return errUserNotFound
		}
		if err != nil {
			return err
		}
		e := Render(ev)
		e.To = to
		return m.Send(ctx, tx, e)
	}
}

// Render fills section 6.5's template for ev. To is left empty.
func Render(ev Event) Email {
	e := Email{EventID: ev.EventID, BookingID: ev.BookingID, UserID: ev.UserID}
	var b strings.Builder
	b.WriteString("Hi,\n\n")
	if ev.Type == events.TypeConfirmed {
		e.Kind = KindConfirmed
		e.Subject = "Your booking at " + ev.HotelName + " is confirmed"
		nights := "nights"
		if ev.Nights == 1 {
			nights = "night"
		}
		free := "No"
		if ev.FreeCancellation {
			free = "Yes, until the day before check-in"
		}
		fmt.Fprintf(&b, "Your booking #%d is confirmed.\n\n", ev.BookingID)
		fmt.Fprintf(&b, "Hotel: %s\nRoom: %s\nCheck-in: %s\nCheck-out: %s (%d %s)\nGuests: %d\nTotal paid: %s %s\nFree cancellation: %s\n\n",
			ev.HotelName, ev.RoomTypeName, ev.CheckIn, ev.CheckOut, ev.Nights, nights, ev.Guests, ev.Currency, ev.TotalPrice, free)
	} else {
		e.Kind = KindCancelled
		e.Subject = "Your booking at " + ev.HotelName + " is cancelled"
		fmt.Fprintf(&b, "Your booking #%d at %s, %s to %s, is cancelled.\n\n", ev.BookingID, ev.HotelName, ev.CheckIn, ev.CheckOut)
		if ev.RefundAmount != nil {
			fmt.Fprintf(&b, "We are refunding %s %s to your card.\n\n", ev.Currency, *ev.RefundAmount)
		} else {
			b.WriteString("This booking was not refundable, so no refund is due.\n\n")
		}
	}
	b.WriteString("Roomlock\n")
	e.Subject = strings.NewReplacer("\r", " ", "\n", " ").Replace(e.Subject)
	e.Body = b.String()
	return e
}
