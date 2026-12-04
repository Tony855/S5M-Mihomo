package app
import "testing"
func TestIsInternalSettingKey(t *testing.T) { for _,k:=range []string{"jwt_secret","mihomo_secret_controller"} { if !isInternalSettingKey(k) { t.Errorf("%q should be internal",k) } }; for _,k:=range []string{"tun_enable","subscribe_url","theme"} { if isInternalSettingKey(k) { t.Errorf("%q should be public",k) } } }
