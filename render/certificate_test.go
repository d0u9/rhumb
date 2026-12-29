package render

import (
	"strings"
	"testing"
)

// pinnedCertificate and the two pins below were made with openssl, so the
// functions are checked against the tool a person would compare them with.
const pinnedCertificate = `-----BEGIN CERTIFICATE-----
MIIBjTCCATOgAwIBAgIURSairPCz9eUmpPLZzBM5DqYS4o8wCgYIKoZIzj0EAwIw
HTEbMBkGA1UEAwwSc2VydmVyLmV4YW1wbGUuY29tMB4XDTI2MTIyOTAxMzA0N1oX
DTM2MTIyNjAxMzA0N1owHTEbMBkGA1UEAwwSc2VydmVyLmV4YW1wbGUuY29tMFkw
EwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEJrEcAqL36qRdm0C4+y5Kusg0sWKFUcud
tfTqnHU5F4I2g5y5zeut1oWMi3fikCdQZAuXsMEGI/z+qS1zyOafsaNRME8wHQYD
VR0OBBYEFGeoE4VvBTGlJX1gnsCFgSxJIjloMA8GA1UdEwEB/wQFMAMBAf8wHQYD
VR0RBBYwFIISc2VydmVyLmV4YW1wbGUuY29tMAoGCCqGSM49BAMCA0gAMEUCIDR/
WJXHZqOJPE3DiVYyZSnKaT6JRqgMgof2QnPSBIwnAiEA2wXUY7wo7wdL1R8vnzh+
5Y+u10k/FfGhjRJ+jzeKvU4=
-----END CERTIFICATE-----`

func TestCertificatePins(t *testing.T) {
	for _, text := range []string{pinnedCertificate, pinnedCertificate + "\n" + pinnedCertificate} {
		if got, err := certFingerprintFunc(text); err != nil || got != "B3:86:2A:1B:99:8D:3E:57:22:FC:55:9F:40:01:DE:FD:32:0B:AA:95:39:3A:E3:72:61:DA:A3:C2:62:BE:BC:98" {
			t.Errorf("certFingerprint = %q, %v", got, err)
		}
		if got, err := certPublicKeyPinFunc(text); err != nil || got != "LDqNqISiXIMpI2xw5+CptE307Axfa7msYd/f+ma8EWQ=" {
			t.Errorf("certPublicKeyPin = %q, %v", got, err)
		}
	}
}

func TestCertificatePins_RefuseWhatIsNoCertificate(t *testing.T) {
	for name, text := range map[string]string{
		"empty":          "",
		"text":           "example-text",
		"another block":  strings.ReplaceAll(pinnedCertificate, "CERTIFICATE", "EXAMPLE"),
		"does not parse": "-----BEGIN CERTIFICATE-----\nZXhhbXBsZQ==\n-----END CERTIFICATE-----\n",
	} {
		for _, pin := range []func(string) (string, error){certFingerprintFunc, certPublicKeyPinFunc} {
			got, err := pin(text)
			if err == nil {
				t.Errorf("%s: gave %q, want an error", name, got)
			} else if strings.Contains(err.Error(), "example-text") || strings.Contains(err.Error(), "ZXhh") {
				t.Errorf("%s: the error quotes the text: %v", name, err)
			}
		}
	}
}
