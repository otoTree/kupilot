package platform

import "testing"

func TestSafeVolumeMountPath(t *testing.T) {
	t.Parallel()
	tests := map[string]bool{
		"/data":                          true,
		"/var/lib/application/cache":     true,
		"/":                              false,
		"relative":                       false,
		" /data":                         false,
		"/data ":                         false,
		"/data/../secrets":               false,
		"/proc":                          false,
		"/proc/sys":                      false,
		"/sys/kernel":                    false,
		"/dev/shm":                       false,
		"/etc/kubernetes/admin.conf":     false,
		"/var/run/secrets/kubernetes.io": false,
	}
	for path, expected := range tests {
		path, expected := path, expected
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			if actual := safeVolumeMountPath(path); actual != expected {
				t.Fatalf("safeVolumeMountPath(%q) = %t, want %t", path, actual, expected)
			}
		})
	}
}
