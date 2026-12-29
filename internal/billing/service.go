package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"bhm-be-go/internal/platform"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	pool *pgxpool.Pool
	loc  *time.Location
}

func NewService(pool *pgxpool.Pool, loc *time.Location) *Service {
	return &Service{pool: pool, loc: loc}
}

type Invoice struct {
	ID                 string `json:"id"`
	InvoiceNumber      string `json:"invoiceNumber"`
	Status             string `json:"status"`
	IssueDate          string `json:"issueDate"`
	DueDate            string `json:"dueDate"`
	BillingPeriodStart string `json:"billingPeriodStart"`
	BillingPeriodEnd   string `json:"billingPeriodEnd"`
	TotalAmount        int64  `json:"totalAmount"`
	PaidAmount         int64  `json:"paidAmount"`
	OutstandingAmount  int64  `json:"outstandingAmount"`
	PaymentStatus      string `json:"paymentStatus"`
}

type Payment struct {
	ID            string    `json:"id"`
	PaymentNumber string    `json:"paymentNumber"`
	InvoiceID     string    `json:"invoiceId"`
	InvoiceNumber string    `json:"invoiceNumber"`
	Amount        int64     `json:"amount"`
	Method        string    `json:"method"`
	Reference     string    `json:"reference"`
	PaidAt        time.Time `json:"paidAt"`
	Status        string    `json:"status"`
}

type Finance struct {
	CurrentInvoice   *Invoice  `json:"currentInvoice"`
	PaymentHistory   []Payment `json:"paymentHistory"`
	TotalOutstanding int64     `json:"totalOutstanding"`
}

// CreateRentInvoice implements leasing.InvoiceIssuer. It is called inside the
// check-in transaction so the lease and its first bill commit atomically.
func (s *Service) CreateRentInvoice(ctx context.Context, tx pgx.Tx, propertyID, leaseID string, monthlyRent int64, periodStart string) error {
	start, err := time.Parse("2006-01-02", periodStart)
	if err != nil {
		return platform.Unprocessable("VALIDATION_FAILED", "Lease start date is invalid.")
	}
	end := addMonthClamped(start, 1)
	issueDate := time.Now().In(s.loc).Format("2006-01-02")
	year := time.Now().In(s.loc).Year()

	var propertyCode string
	if err := tx.QueryRow(ctx, `SELECT code FROM properties WHERE id = $1`, propertyID).Scan(&propertyCode); err != nil {
		return err
	}
	var sequence int
	err = tx.QueryRow(ctx, `
		INSERT INTO document_sequences (property_id, document_type, year, last_number)
		VALUES ($1, 'INVOICE', $2, 1)
		ON CONFLICT (property_id, document_type, year)
		DO UPDATE SET last_number = document_sequences.last_number + 1
		RETURNING last_number`, propertyID, year,
	).Scan(&sequence)
	if err != nil {
		return err
	}
	invoiceNumber := fmt.Sprintf("INV-%s-%d-%06d", propertyCode, year, sequence)
	var invoiceID string
	err = tx.QueryRow(ctx, `
		INSERT INTO invoices
			(property_id, lease_id, invoice_number, issue_date, due_date, billing_period_start, billing_period_end)
		VALUES ($1, $2, $3, $4::date, $5::date, $5::date, $6::date)
		RETURNING id`,
		propertyID, leaseID, invoiceNumber, issueDate, periodStart, end.Format("2006-01-02"),
	).Scan(&invoiceID)
	if err != nil {
		if isUnique(err) {
			return platform.Conflict("INVALID_STATE", "A rent invoice already exists for this lease period.")
		}
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO invoice_line_items (invoice_id, line_type, description, amount)
		VALUES ($1, 'RENT', $2, $3)`,
		invoiceID,
		fmt.Sprintf("Monthly rent %s to %s", start.Format("2006-01-02"), end.AddDate(0, 0, -1).Format("2006-01-02")),
		monthlyRent,
	)
	return err
}

func addMonthClamped(date time.Time, months int) time.Time {
	firstOfTarget := time.Date(date.Year(), date.Month()+time.Month(months), 1, 0, 0, 0, 0, date.Location())
	lastDay := time.Date(firstOfTarget.Year(), firstOfTarget.Month()+1, 0, 0, 0, 0, 0, date.Location()).Day()
	day := date.Day()
	if day > lastDay {
		day = lastDay
	}
	return time.Date(firstOfTarget.Year(), firstOfTarget.Month(), day, 0, 0, 0, 0, date.Location())
}

// NextMonthClamped is exported for tests and future billing-period callers.
func NextMonthClamped(date time.Time) time.Time { return addMonthClamped(date, 1) }

func (s *Service) GetFinanceForLease(ctx context.Context, leaseID string) (Finance, error) {
	finance := Finance{PaymentHistory: []Payment{}}
	var invoice Invoice
	err := s.pool.QueryRow(ctx, `
		SELECT b.id, b.invoice_number, b.status,
		       to_char(b.issue_date, 'YYYY-MM-DD'), to_char(b.due_date, 'YYYY-MM-DD'),
		       to_char(b.billing_period_start, 'YYYY-MM-DD'), to_char(b.billing_period_end, 'YYYY-MM-DD'),
		       b.total_amount, b.paid_amount, b.outstanding_amount, b.payment_status
		FROM invoice_balances b
		JOIN invoices i ON i.id = b.id
		WHERE b.lease_id = $1 AND b.status = 'ISSUED'
		ORDER BY i.created_at DESC, b.billing_period_start DESC
		LIMIT 1`, leaseID,
	).Scan(
		&invoice.ID, &invoice.InvoiceNumber, &invoice.Status, &invoice.IssueDate, &invoice.DueDate,
		&invoice.BillingPeriodStart, &invoice.BillingPeriodEnd, &invoice.TotalAmount, &invoice.PaidAmount,
		&invoice.OutstandingAmount, &invoice.PaymentStatus,
	)
	if err == nil {
		finance.CurrentInvoice = &invoice
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Finance{}, err
	}
	if err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(outstanding_amount), 0)::bigint
		FROM invoice_balances
		WHERE lease_id = $1 AND status = 'ISSUED'`, leaseID,
	).Scan(&finance.TotalOutstanding); err != nil {
		return Finance{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT p.id, p.payment_number, p.invoice_id, i.invoice_number, p.amount,
		       p.method, p.external_reference, p.paid_at, p.status
		FROM payments p
		JOIN invoices i ON i.id = p.invoice_id
		WHERE p.lease_id = $1
		ORDER BY p.paid_at DESC, p.created_at DESC`, leaseID)
	if err != nil {
		return Finance{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var payment Payment
		if err := rows.Scan(
			&payment.ID, &payment.PaymentNumber, &payment.InvoiceID, &payment.InvoiceNumber,
			&payment.Amount, &payment.Method, &payment.Reference, &payment.PaidAt, &payment.Status,
		); err != nil {
			return Finance{}, err
		}
		finance.PaymentHistory = append(finance.PaymentHistory, payment)
	}
	return finance, rows.Err()
}

func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
