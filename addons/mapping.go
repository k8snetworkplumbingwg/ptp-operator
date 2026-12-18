package mapping

import (
	"github.com/k8snetworkplumbingwg/ptp-operator/addons/generic"
	"github.com/k8snetworkplumbingwg/ptp-operator/addons/intel"
	"github.com/k8snetworkplumbingwg/ptp-operator/addons/phcfirststep"
	"github.com/k8snetworkplumbingwg/ptp-operator/pkg/plugin"
)

var PluginMapping = map[string]plugin.New{
	"reference":      generic.Reference,
	"ntpfailover":    generic.NtpFailover,
	"phc-first-step": phcfirststep.New,
	"e810":           intel.E810,
	"e825":           intel.E825,
	"e830":           intel.E830,
}
