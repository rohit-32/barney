package store

// DiscoveryProgress is the live status of the current or last discovery run,
// persisted as a setting so the dashboard can show progress while the worker
// searches.
type DiscoveryProgress struct {
	Status    string `json:"status"`
	Step      int    `json:"step"`
	Total     int    `json:"total"`
	Kept      int    `json:"kept"`
	Dropped   int    `json:"dropped"`
	Message   string `json:"message"`
	UpdatedAt string `json:"updated_at"`
}

const DiscoverProgressKey = "discover_progress"

// Project is the single active workspace row.
type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Domain      string `json:"domain"`
	Description string `json:"description"`
	Active      bool   `json:"active"`
	DBPath      string `json:"-"`
}

// Company is one discovered domain.
type Company struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Domain    string `json:"domain"`
	Size      int    `json:"size"`
	Geo       string `json:"geo"`
	Score     int    `json:"score"`
	Status    string `json:"status"`
	Reason    string `json:"reason"`
	CreatedAt string `json:"created_at"`
}

// Observation is a ranked signal fired against a company.
type Observation struct {
	ID         string  `json:"id"`
	CompanyID  string  `json:"company_id"`
	Code       string  `json:"signal_code"`
	Value      string  `json:"value_text"`
	Confidence float64 `json:"confidence"`
	Evidence   string  `json:"evidence"`
	ObservedAt string  `json:"observed_at"`
}

// Prospect is one person at a company.
type Prospect struct {
	ID          string `json:"id"`
	CompanyID   string `json:"company_id"`
	Name        string `json:"name"`
	Title       string `json:"title"`
	Email       string `json:"email"`
	EmailStatus string `json:"email_status"`
	Score       int    `json:"score"`
	Status      string `json:"status"`
	LinkedIn    string `json:"linkedin_url"`
	CreatedAt   string `json:"created_at"`
	Company     string `json:"company"`
	Domain      string `json:"domain"`
}

// Mailbox is a sending/reading identity. Credentials live encrypted under
// CredentialName.
type Mailbox struct {
	ID             string `json:"id"`
	Provider       string `json:"provider"`
	Email          string `json:"email"`
	DisplayName    string `json:"display_name"`
	CredentialName string `json:"credential_name"`
	DailyCap       int    `json:"daily_cap"`
	WarmupDay      int    `json:"warmup_day"`
	WarmupStarted  string `json:"warmup_started"`
	SendWindow     string `json:"send_window"`
	Timezone       string `json:"timezone"`
	Status         string `json:"status"`
	DMARC          bool   `json:"dmarc"`
	LastError      string `json:"last_error,omitempty"`
	CreatedAt      string `json:"created_at"`
}

// TemplateStep is one step of a sequence. Delay is free text ("Day 0").
type TemplateStep struct {
	Delay      string `json:"delay"`
	DelayHours int    `json:"delay_hours"`
	Subject    string `json:"subject"`
	Body       string `json:"body"`
}

// Template is a reusable sequence for one offer.
type Template struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Offer     string         `json:"offer"`
	On        bool           `json:"on"`
	Steps     []TemplateStep `json:"steps"`
	CreatedAt string         `json:"created_at"`
}

// Campaign is a template run against companies.
type Campaign struct {
	ID         string `json:"id"`
	TemplateID string `json:"template_id"`
	Status     string `json:"status"`
	Sequence   string `json:"sequence"`
	CreatedAt  string `json:"created_at"`
}

// OutboxRow is a draft or approved email joined with its people and company.
type OutboxRow struct {
	ID           string `json:"id"`
	ProspectID   string `json:"prospect_id"`
	ProspectName string `json:"prospect_name"`
	CompanyID    string `json:"company_id"`
	Company      string `json:"company"`
	Email        string `json:"email"`
	EmailStatus  string `json:"email_status"`
	MailboxID    string `json:"mailbox_id"`
	CampaignID   string `json:"campaign_id"`
	TemplateName string `json:"template_name"`
	Step         int    `json:"step"`
	Subject      string `json:"subject"`
	Body         string `json:"body"`
	Status       string `json:"status"`
	SendAt       string `json:"send_at"`
	Kind         string `json:"kind"`
	ThreadID     string `json:"thread_id"`
	InReplyTo    string `json:"in_reply_to"`
	SignalCode   string `json:"signal_code"`
	Score        int    `json:"score"`
	Error        string `json:"error"`
	CreatedAt    string `json:"created_at"`
	SentAt       string `json:"sent_at"`
}

// Draft is the insert shape for an outbox row.
type Draft struct {
	ProspectID string
	MailboxID  string
	CampaignID string
	Step       int
	Subject    string
	Body       string
	Status     string
	SendAt     string
	Kind       string
	ThreadID   string
	InReplyTo  string
	SignalCode string
	Score      int
}

// Conversation is a reply thread with one prospect.
type Conversation struct {
	ID           string `json:"id"`
	ProspectID   string `json:"prospect_id"`
	CompanyID    string `json:"company_id"`
	Status       string `json:"status"`
	LastIntent   string `json:"last_intent"`
	SnoozedUntil string `json:"snoozed_until"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// Inbound is one received message.
type Inbound struct {
	ID                string `json:"id"`
	ProspectID        string `json:"prospect_id"`
	CompanyID         string `json:"company_id"`
	From              string `json:"from"`
	Subject           string `json:"subject"`
	Body              string `json:"body"`
	Kind              string `json:"kind"`
	InternetMessageID string `json:"internet_message_id"`
	ReceivedAt        string `json:"received_at"`
}

// Suppression is an email or domain that must never be contacted.
type Suppression struct {
	ID        string `json:"id"`
	Value     string `json:"value"`
	Kind      string `json:"kind"`
	Reason    string `json:"reason"`
	Source    string `json:"source"`
	CreatedAt string `json:"created_at"`
}

// Job is a durable background unit of work.
type Job struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	SubjectID  string `json:"subject_id"`
	Status     string `json:"status"`
	RunAt      string `json:"run_at"`
	Attempts   int    `json:"attempts"`
	LeaseUntil string `json:"lease_until"`
	LastError  string `json:"last_error"`
	CreatedAt  string `json:"created_at"`
}

// Event is one line of the audit trail rendered on Today.
type Event struct {
	Kind     string `json:"kind"`
	Text     string `json:"text"`
	NeedsYou bool   `json:"needs_you"`
	At       string `json:"at"`
}
