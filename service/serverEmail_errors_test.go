package service

import (
	"bufio"
	"errors"
	"net"
	"net/textproto"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestServerEmailSend_OmitsAddressFromErrors requires that no failed send reports the
// address it was for, and that a refusal still says why
func TestServerEmailSend_OmitsAddressFromErrors(t *testing.T) {

	// BUG-006096: the mail server's refusal and the mail library's parse error both quote
	// the address, and derp stores the wrapped error whole
	const address = "sarah@connor.example"

	// send delivers test-email through a fake mail server, and returns the error it reports
	send := func(t *testing.T, refuseRecipients bool, extra string, values mapof.Any) error {
		t.Helper()

		service := testServerEmail()
		require.NoError(t, service.Add(testFilesystem(), testDefinition(extra)))

		return service.Send(fakeSMTPConnection(t, refuseRecipients), config.Owner{DisplayName: "Owner", EmailAddress: "owner@site.example"}, "test-email", values)
	}

	t.Run("a recipient the mail server refuses", func(t *testing.T) {
		err := send(t, true, "", mapof.Any{"To": address})
		require.Error(t, err)
		require.Equal(t, "Sending email", derp.Message(err))
		secretcheck.RequireAbsent(t, err, address)

		// The reply code and the server's reason survive, because they say what went wrong
		requirePresent(t, err, "550")
		requirePresent(t, err, "5.1.1 <REDACTED>: Recipient address rejected")
	})

	t.Run("a To address that does not parse", func(t *testing.T) {
		const typo = "sarah..connor@connor.example"
		err := send(t, false, "", mapof.Any{"To": typo})
		require.Error(t, err)
		require.Equal(t, "Invalid email header", derp.Message(err))
		secretcheck.RequireAbsent(t, err, typo)
		requirePresent(t, err, "Header: [To]")
	})

	t.Run("a Reply-To address that does not parse", func(t *testing.T) {
		const typo = "sarah@@connor.example"
		err := send(t, false, `headers: {"Reply-To": "{{.ReplyTo}}"}`, mapof.Any{"To": "owner@site.example", "ReplyTo": typo})
		require.Error(t, err)
		require.Equal(t, "Invalid email header", derp.Message(err))
		secretcheck.RequireAbsent(t, err, typo)
		requirePresent(t, err, "Header: [Reply-To]")
	})

	t.Run("a recipient the mail server accepts", func(t *testing.T) {
		require.NoError(t, send(t, false, "", mapof.Any{"To": address}))
	})
}

// TestRedactMailError covers each kind of error that the mail library returns
func TestRedactMailError(t *testing.T) {

	t.Run("nil", func(t *testing.T) {
		require.NoError(t, redactMailError(nil))
	})

	t.Run("typed nil reply", func(t *testing.T) {
		var reply *textproto.Error
		result := redactMailError(reply)
		require.Error(t, result)
		require.Equal(t, "mail library returned a nil error", result.Error())
	})

	t.Run("reply keeps its type and code", func(t *testing.T) {
		reply := &textproto.Error{Code: 550, Msg: "5.1.1 <sarah@connor.example>: Recipient address rejected"}
		result := redactMailError(reply)

		var redacted *textproto.Error
		require.True(t, errors.As(result, &redacted))
		require.Equal(t, 550, redacted.Code)
		require.Equal(t, "5.1.1 <REDACTED>: Recipient address rejected", redacted.Msg)

		// The caller's error is not changed
		require.Equal(t, "5.1.1 <sarah@connor.example>: Recipient address rejected", reply.Msg)
	})

	t.Run("other error is redacted", func(t *testing.T) {
		err := errors.New("Mail Error: mail: no angle-addr; Header: [To] Address: [sarah@connor.example]")
		// Square brackets are legal inside an address, so redact replaces them with the address
		require.Equal(t, "Mail Error: mail: no angle-addr; Header: [To] Address: REDACTED", redactMailError(err).Error())
	})

	t.Run("other error without an address is kept", func(t *testing.T) {
		err := errors.New("Mail Error: SMTP Send timed out")
		require.Equal(t, "Mail Error: SMTP Send timed out", redactMailError(err).Error())
	})
}

// requirePresent fails unless value appears in at least one form of err that ErrorLog can store
func requirePresent(t *testing.T, err error, value string) {
	t.Helper()
	forms, findErr := secretcheck.Find(err, value)
	require.NoError(t, findErr)
	require.NotEmpty(t, forms, "%q is missing from every form of the error", value)
}

// fakeSMTPConnection starts a mail server on a local port for the length of the test, and returns
// a connection to it. With refuseRecipients, it refuses every recipient as Postfix does: by name.
func fakeSMTPConnection(t *testing.T, refuseRecipients bool) config.SMTPConnection {

	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	// Answer each connection until the listener closes
	go func() {
		for {
			conn, err := listener.Accept()

			if err != nil {
				return
			}

			go fakeSMTPSession(conn, refuseRecipients)
		}
	}()

	address, isTCP := listener.Addr().(*net.TCPAddr)
	require.True(t, isTCP)

	return config.SMTPConnection{Hostname: "127.0.0.1", Port: address.Port, Username: "user", Password: "password"}
}

// fakeSMTPSession answers one SMTP conversation, enough of it for go-simple-mail to send a message
func fakeSMTPSession(conn net.Conn, refuseRecipients bool) {

	defer func() { _ = conn.Close() }()

	reader := bufio.NewReader(conn)
	reply := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	inData := false

	reply("220 fake ESMTP")

	for {
		line, err := reader.ReadString('\n')

		if err != nil {
			return
		}

		// The message body ends with a line holding one period
		if inData {
			if line == ".\r\n" {
				inData = false
				reply("250 2.0.0 Ok: queued")
			}
			continue
		}

		command := strings.ToUpper(line)

		switch {
		case strings.HasPrefix(command, "EHLO"):
			reply("250-fake")
			reply("250 AUTH PLAIN LOGIN")

		case strings.HasPrefix(command, "AUTH"):
			reply("235 2.7.0 Authentication successful")

		case strings.HasPrefix(command, "RCPT TO:") && refuseRecipients:
			recipient := strings.TrimSpace(line[len("RCPT TO:"):])
			reply("550 5.1.1 " + recipient + ": Recipient address rejected: User unknown in virtual mailbox table")

		case strings.HasPrefix(command, "DATA"):
			inData = true
			reply("354 End data with <CR><LF>.<CR><LF>")

		case strings.HasPrefix(command, "QUIT"):
			reply("221 2.0.0 Bye")
			return

		default:
			reply("250 2.0.0 Ok")
		}
	}
}
