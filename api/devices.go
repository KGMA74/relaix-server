package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	qrcode "github.com/skip2/go-qrcode"

	"github.com/KGMA74/relaix-server/devices"
	"github.com/KGMA74/relaix-server/events"
	"github.com/KGMA74/relaix-server/hub"
	"github.com/KGMA74/relaix-server/policy"
	"github.com/KGMA74/relaix-server/store"
)

// devicePatchRequest is the operator kill switch: reversible, and it leaves
// the row in place so the fleet list still shows the phone exists.
type devicePatchRequest struct {
	Enabled *bool `json:"enabled"`
}

// handleDeleteDevice retires a phone permanently.
//
// The jobs it sent survive — their device columns are ON DELETE SET NULL — so
// deleting a handset removes it from the fleet without erasing the record of
// what it did.
//
// An open stream dies on its own rather than being torn down here: every
// message on Connect is authenticated against the stored token hash, which is
// gone with the row, so the next frame is rejected. Disabling works the same
// way, which is why neither needs to reach into the hub.
func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseID(w, r)
	if !ok {
		return
	}

	dev, ok := s.ownedDevice(w, r, id)
	if !ok {
		return
	}

	err := s.store.Devices().Delete(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such device")
		return
	case err != nil:
		s.opts.Logger.Error("could not delete device", "device_id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not delete device")
		return
	}

	s.opts.Logger.Info("device deleted", "device_id", id)
	s.opts.Events.Publish(events.Event{Type: events.DeviceRemoved, DeviceID: id.String(), AccountID: dev.AccountID})
	w.WriteHeader(http.StatusNoContent)
}

// handlePatchDevice flips the enabled flag.
//
// Separate from DELETE on purpose: an operator silencing a phone for an
// afternoon and one retiring it for good want different things, and only one
// of them is reversible.
func (s *Server) handlePatchDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseID(w, r)
	if !ok {
		return
	}

	var req devicePatchRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, s.opts.MaxBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "body is not valid JSON")
		return
	}
	if req.Enabled == nil {
		// A pointer, so "enabled": false is distinguishable from an empty
		// body; without that check the zero value would silently disable a
		// device on a malformed request.
		writeError(w, http.StatusBadRequest, "invalid_request", "enabled is required")
		return
	}

	ctx := r.Context()
	owned, ok := s.ownedDevice(w, r, id)
	if !ok {
		return
	}
	err := s.store.Devices().SetEnabled(ctx, id, *req.Enabled)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such device")
		return
	case err != nil:
		s.opts.Logger.Error("could not update device", "device_id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not update device")
		return
	}

	s.opts.Logger.Info("device enabled flag set", "device_id", id, "enabled", *req.Enabled)
	if !*req.Enabled {
		// Off now, not at its next heartbeat: until then it would still look
		// ready, and the phone would not know it had been paused. It
		// reconnects, is refused as disabled, and waits to be re-enabled.
		if err := s.hub.Disconnect(ctx, id, "disabled by operator"); err != nil {
			s.opts.Logger.Warn("could not disconnect disabled device", "device_id", id, "err", err)
		}
	}
	s.opts.Events.Publish(events.Event{Type: events.DeviceUpdated, DeviceID: id.String(), AccountID: owned.AccountID})

	device, err := s.store.Devices().Get(ctx, id)
	if err != nil {
		writeJSON(w, http.StatusOK, nil)
		return
	}
	writeJSON(w, http.StatusOK, deviceResponse{
		DeviceID:    device.ID.String(),
		Label:       device.Label,
		PhoneNumber: device.PhoneNumber,
		Enabled:     device.Enabled,
		Model:       device.Model,
		OSVersion:   device.OSVersion,
		Carrier:     device.Carrier,
		CreatedAt:   device.CreatedAt.UTC().Format(time.RFC3339),
	})
}

// deviceResponse merges what the database knows about a device with what the
// hub knows about its connection. Neither half is enough on its own: the
// database has the identity and the hub has the liveness.
type deviceResponse struct {
	DeviceID    string `json:"deviceId"`
	Label       string `json:"label"`
	PhoneNumber string `json:"phoneNumber,omitempty"`
	Enabled     bool   `json:"enabled"`
	Connected   bool   `json:"connected"`
	Ready       bool   `json:"ready"`
	// NotReadyReason says why an enabled, connected device takes no work: one
	// of hub.Blocker's values. Absent for a ready one, and for one that is off.
	NotReadyReason string `json:"notReadyReason,omitempty"`
	Model          string `json:"model,omitempty"`
	OSVersion      string `json:"osVersion,omitempty"`
	Carrier        string `json:"carrier,omitempty"`
	// Sims lists the subscriptionId values valid for this device's
	// subscriptionId on POST /send. Empty on a single-SIM phone, or one that
	// has never registered — PhoneNumber and Carrier above already describe
	// that case.
	Sims   []simResponse   `json:"sims,omitempty"`
	Health *healthResponse `json:"health,omitempty"`
	// TimeZone is the zone the phone reports; Policy's windows default to it.
	TimeZone string `json:"timeZone,omitempty"`
	// Capabilities is what the phone's agent can do beyond sending SMS:
	// "ussd", "ussd_menu", "inbound_sms".
	Capabilities []string      `json:"capabilities"`
	Policy       policy.Policy `json:"policy"`
	// AvailableNow: the device's own hours are open at this moment (SIM
	// hours aside). A ready device outside them takes no job.
	AvailableNow bool `json:"availableNow"`
	// Usage is what the device was handed over the send-limit windows, as the
	// scheduler counts it — the figures its caps are compared with.
	Usage      usageResponse `json:"usage"`
	LastSeenAt *string       `json:"lastSeenAt,omitempty"`
	CreatedAt  string        `json:"createdAt"`
	// Circuit is present while the device is set aside after failures in a
	// row (state "open", until a time) or on trial with one job at a time
	// (state "trial"). Absent for a device in the rotation.
	Circuit *circuitResponse `json:"circuit,omitempty"`
}

type circuitResponse struct {
	State    string  `json:"state"`
	Failures int     `json:"failures"`
	Until    *string `json:"until,omitempty"`
}

func toCircuitResponse(c hub.Circuit) *circuitResponse {
	if c.State == "" || c.State == hub.CircuitClosed {
		return nil
	}
	r := &circuitResponse{State: string(c.State), Failures: c.Failures}
	if !c.Until.IsZero() {
		until := c.Until.UTC().Format(time.RFC3339)
		r.Until = &until
	}
	return r
}

type usageResponse struct {
	LastHour int `json:"lastHour"`
	LastDay  int `json:"lastDay"`
	// Sims is the same per subscription id, for SIMs named on their jobs.
	Sims map[int32]usageCount `json:"sims,omitempty"`
}

type usageCount struct {
	LastHour int `json:"lastHour"`
	LastDay  int `json:"lastDay"`
}

// simResponse merges a SIM's identity with its latest health, matching how an
// operator thinks about a SIM even though the two live in separate proto
// messages and separate columns.
type simResponse struct {
	SubscriptionID int32  `json:"subscriptionId"`
	SlotIndex      int32  `json:"slotIndex"`
	PhoneNumber    string `json:"phoneNumber,omitempty"`
	Carrier        string `json:"carrier,omitempty"`
	DisplayName    string `json:"displayName,omitempty"`
	IsDefaultSMS   bool   `json:"isDefaultSms"`
	// SignalStrength, SimReady and SentLastHour are zero-valued until the
	// first heartbeat carries this subscription's health.
	SignalStrength int  `json:"signalStrength"`
	SimReady       bool `json:"simReady"`
	SentLastHour   int  `json:"sentLastHour"`
}

type healthResponse struct {
	BatteryLevel int  `json:"batteryLevel"`
	IsCharging   bool `json:"isCharging"`
	// SignalStrength is the normalized 0-4 level, not dBm — see
	// docs/protocol.md for why raw values are not comparable across a fleet.
	SignalStrength int    `json:"signalStrength"`
	NetworkType    string `json:"networkType,omitempty"`
	SimReady       bool   `json:"simReady"`
	SentLastHour   int    `json:"sentLastHour"`
	PermissionsOK  bool   `json:"permissionsOk"`
	ReportedAt     string `json:"reportedAt"`
}

// toSimResponses joins SIM identity with the latest per-SIM health, keyed by
// subscriptionId. A SIM the device has never sent health for still appears —
// identity is known at Register, before any heartbeat.
func toSimResponses(info []store.SimInfo, health []store.SimHealth) []simResponse {
	if len(info) == 0 {
		return nil
	}
	byID := make(map[int32]store.SimHealth, len(health))
	for _, h := range health {
		byID[h.SubscriptionID] = h
	}
	out := make([]simResponse, len(info))
	for i, s := range info {
		h := byID[s.SubscriptionID]
		out[i] = simResponse{
			SubscriptionID: s.SubscriptionID,
			SlotIndex:      s.SlotIndex,
			PhoneNumber:    s.PhoneNumber,
			Carrier:        s.Carrier,
			DisplayName:    s.DisplayName,
			IsDefaultSMS:   s.IsDefaultSMS,
			SignalStrength: h.SignalStrength,
			SimReady:       h.SimReady,
			SentLastHour:   h.SentLastHour,
		}
	}
	return out
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	stored, err := s.store.Devices().List(ctx, principal(r).Scope())
	if err != nil {
		s.opts.Logger.Error("could not list devices", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not list devices")
		return
	}

	connected, err := s.hub.ListConnected(ctx)
	if err != nil {
		s.opts.Logger.Error("could not list connections", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not list devices")
		return
	}
	ready, err := s.hub.ListReady(ctx)
	if err != nil {
		s.opts.Logger.Error("could not list ready devices", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not list devices")
		return
	}

	now := s.opts.Now()
	counts, err := s.store.Jobs().CountDispatched(ctx, now.Add(-time.Hour), now.Add(-24*time.Hour))
	if err != nil {
		s.opts.Logger.Error("could not count dispatched jobs", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not list devices")
		return
	}
	usage := make(map[uuid.UUID]*usageResponse)
	for _, c := range counts {
		u := usage[c.DeviceID]
		if u == nil {
			u = &usageResponse{}
			usage[c.DeviceID] = u
		}
		u.LastHour += c.LastHour
		u.LastDay += c.LastDay
		if c.SubscriptionID != nil {
			if u.Sims == nil {
				u.Sims = map[int32]usageCount{}
			}
			u.Sims[*c.SubscriptionID] = usageCount{LastHour: c.LastHour, LastDay: c.LastDay}
		}
	}

	live := make(map[string]hub.DeviceState, len(connected))
	for _, d := range connected {
		live[d.DeviceID.String()] = d
	}
	isReady := make(map[string]bool, len(ready))
	for _, d := range ready {
		isReady[d.DeviceID.String()] = true
	}

	out := make([]deviceResponse, 0, len(stored))
	for _, d := range stored {
		id := d.ID.String()
		conn, online := live[id]

		resp := deviceResponse{
			DeviceID:     id,
			Label:        d.Label,
			PhoneNumber:  d.PhoneNumber,
			Enabled:      d.Enabled,
			Connected:    online,
			Ready:        isReady[id],
			Model:        d.Model,
			OSVersion:    d.OSVersion,
			Carrier:      d.Carrier,
			CreatedAt:    d.CreatedAt.UTC().Format(time.RFC3339),
			TimeZone:     d.TimeZone,
			Capabilities: nonNilStrings(d.Capabilities),
			Policy:       d.Policy,
			AvailableNow: d.Policy.Availability.Open(now, d.TimeZone),
		}
		if online && d.Enabled && !resp.Ready {
			resp.NotReadyReason = string(conn.Blocker)
		}
		if u := usage[d.ID]; u != nil {
			resp.Usage = *u
		}

		// Prefer the hub's health: it is the live snapshot, while the stored
		// one is whatever survived the last write.
		health := d.Health
		if online && conn.Health != nil {
			health = conn.Health
		}
		resp.Health = toHealthResponse(health)

		var simHealth []store.SimHealth
		if health != nil {
			simHealth = health.Sims
		}
		resp.Sims = toSimResponses(d.Sims, simHealth)

		if online {
			at := conn.LastSeenAt.UTC().Format(time.RFC3339)
			resp.LastSeenAt = &at
			resp.Circuit = toCircuitResponse(conn.Circuit)
		} else if d.LastSeenAt != nil {
			at := d.LastSeenAt.UTC().Format(time.RFC3339)
			resp.LastSeenAt = &at
		}

		out = append(out, resp)
	}

	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

// enrollTokenResponse is what an operator gets to onboard a phone.
type enrollTokenResponse struct {
	// Token is returned once and never stored in plaintext.
	Token     string `json:"token"`
	ExpiresAt string `json:"expiresAt"`
	// Payload is what the QR encodes: the endpoint alongside the token, so the
	// agent needs no separate manual configuration step.
	Payload string `json:"payload"`
	// QRCodePNG is the same payload as a base64 PNG, for embedding directly in
	// an operator UI. Request ?format=png to get the image itself instead.
	QRCodePNG string `json:"qrCodePngBase64"`
}

// enrollPayload is the JSON encoded into the QR code.
type enrollPayload struct {
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
}

func (s *Server) handleEnrollToken(w http.ResponseWriter, r *http.Request) {
	if s.enroller == nil {
		writeError(w, http.StatusNotImplemented, "not_configured",
			"enrollment is not configured")
		return
	}

	minted, err := s.enroller.MintEnrollmentToken(r.Context(), principal(r).AccountID)
	var refused *devices.RefusedError
	if errors.As(err, &refused) {
		writeError(w, http.StatusForbidden, "enrollment_refused", refused.Reason)
		return
	}
	if err != nil {
		s.opts.Logger.Error("could not mint enrollment token", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not mint token")
		return
	}

	payload, err := json.Marshal(enrollPayload{
		Endpoint: s.opts.PublicURL,
		Token:    minted.Plaintext,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not build payload")
		return
	}

	// Medium recovery: the QR is scanned off a screen at close range, so the
	// extra redundancy of a higher level would only make the code denser for
	// no gain.
	png, err := qrcode.Encode(string(payload), qrcode.Medium, 512)
	if err != nil {
		s.opts.Logger.Error("could not render qr code", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not render qr code")
		return
	}

	if r.URL.Query().Get("format") == "png" {
		// The token is in the image and nowhere else in this response, so it
		// must not be cached by anything between here and the operator.
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(png)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, enrollTokenResponse{
		Token:     minted.Plaintext,
		ExpiresAt: minted.Record.ExpiresAt.UTC().Format(time.RFC3339),
		Payload:   string(payload),
		QRCodePNG: base64.StdEncoding.EncodeToString(png),
	})
}

func toHealthResponse(h *store.DeviceHealth) *healthResponse {
	if h == nil {
		return nil
	}
	return &healthResponse{
		BatteryLevel:   h.BatteryLevel,
		IsCharging:     h.IsCharging,
		SignalStrength: h.SignalStrength,
		NetworkType:    h.NetworkType,
		SimReady:       h.SimReady,
		SentLastHour:   h.SentLastHour,
		PermissionsOK:  h.PermissionsOK,
		ReportedAt:     h.ReportedAt.UTC().Format(time.RFC3339),
	}
}

// nonNilStrings makes an absent list encode as [] rather than null, so a
// client can iterate it without a check.
func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
