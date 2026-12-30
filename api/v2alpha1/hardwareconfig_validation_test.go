package v2alpha1

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	apiextensions "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	crdvalidation "k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

func TestHoldoverCapableTimeCRDValidation(t *testing.T) {
	for _, dir := range []string{"config/crd/bases", "bundle/manifests", "manifests/stable"} {
		t.Run(dir, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", dir, "ptp.openshift.io_hardwareconfigs.yaml"))
			require.NoError(t, err)

			var crd apiextensionsv1.CustomResourceDefinition
			require.NoError(t, utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096).Decode(&crd))
			var root *apiextensionsv1.JSONSchemaProps
			for _, version := range crd.Spec.Versions {
				if version.Name == "v2alpha1" {
					require.NotNil(t, version.Schema)
					root = version.Schema.OpenAPIV3Schema
					break
				}
			}
			require.NotNil(t, root)
			structure := root.Properties["spec"].Properties["profile"].Properties["clockChain"].Properties["structure"]
			require.NotNil(t, structure.Items)
			require.NotNil(t, structure.Items.Schema)
			holdover := structure.Items.Schema.Properties["dpll"].Properties["holdoverParameters"]
			require.Contains(t, holdover.Properties, "holdoverCapableTime")

			var schema apiextensions.JSONSchemaProps
			require.NoError(t, apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(&holdover, &schema, nil))
			validator, _, err := crdvalidation.NewSchemaValidator(&schema)
			require.NoError(t, err)

			for _, tt := range []struct {
				name   string
				params map[string]interface{}
				valid  bool
			}{
				{name: "omitted", params: map[string]interface{}{}, valid: true},
				{name: "negative", params: map[string]interface{}{"holdoverCapableTime": int64(-1)}},
				{name: "zero", params: map[string]interface{}{"holdoverCapableTime": int64(0)}},
				{name: "one", params: map[string]interface{}{"holdoverCapableTime": int64(1)}, valid: true},
				{name: "1800 seconds", params: map[string]interface{}{"holdoverCapableTime": int64(1800)}, valid: true},
			} {
				t.Run(tt.name, func(t *testing.T) {
					result := validator.Validate(tt.params)
					assert.Equal(t, tt.valid, result.IsValid(), "validation errors: %v", result.Errors)
				})
			}
		})
	}
}

func TestWPCHardwareConfigValidation(t *testing.T) {
	// Load the test data file
	testFile := filepath.Join("testdata", "wpc-hwconfig.yaml")
	data, err := os.ReadFile(testFile)
	if err != nil {
		t.Fatalf("Failed to read test file %s: %v", testFile, err)
	}

	// Unmarshal into HardwareConfig
	var hwConfig HardwareConfig
	if err := yaml.Unmarshal(data, &hwConfig); err != nil {
		t.Fatalf("Failed to unmarshal YAML: %v", err)
	}

	// Validate the ClockChain
	if hwConfig.Spec.Profile.ClockChain == nil {
		t.Fatal("ClockChain is nil")
	}

	// Run validation
	if err := hwConfig.Spec.Profile.ClockChain.Validate(); err != nil {
		t.Errorf("Validation failed: %v", err)
	}

	// Additional checks
	t.Run("Structure validation", func(t *testing.T) {
		cc := hwConfig.Spec.Profile.ClockChain

		if len(cc.Structure) == 0 {
			t.Error("Structure should contain at least one subsystem")
		}

		// Check subsystem names are defined
		for i, subsystem := range cc.Structure {
			if subsystem.Name == "" {
				t.Errorf("Subsystem[%d] name is empty", i)
			}
			if subsystem.DPLL.NetworkInterface == "" {
				t.Errorf("Subsystem[%d] networkInterface is empty", i)
			}
		}
	})

	t.Run("Sources validation", func(t *testing.T) {
		cc := hwConfig.Spec.Profile.ClockChain

		if cc.Behavior == nil {
			t.Skip("No behavior section defined")
		}

		// Check that all sources reference valid subsystems
		subsystemNames := make(map[string]bool)
		for _, subsystem := range cc.Structure {
			subsystemNames[subsystem.Name] = true
		}

		for _, source := range cc.Behavior.Sources {
			if source.Subsystem == "" {
				t.Errorf("Source %s has empty subsystem", source.Name)
			}
			if !subsystemNames[source.Subsystem] {
				t.Errorf("Source %s references non-existent subsystem: %s", source.Name, source.Subsystem)
			}
		}
	})

	t.Run("DesiredStates validation", func(t *testing.T) {
		cc := hwConfig.Spec.Profile.ClockChain

		if cc.Behavior == nil {
			t.Skip("No behavior section defined")
		}

		// Check that all desired states reference valid subsystems
		subsystemNames := make(map[string]bool)
		for _, subsystem := range cc.Structure {
			subsystemNames[subsystem.Name] = true
		}

		for _, condition := range cc.Behavior.Conditions {
			for _, desiredState := range condition.DesiredStates {
				if desiredState.DPLL != nil && desiredState.DPLL.Subsystem != "" {
					if !subsystemNames[desiredState.DPLL.Subsystem] {
						t.Errorf("Condition %s references non-existent subsystem: %s",
							condition.Name, desiredState.DPLL.Subsystem)
					}
				}
			}
		}
	})

	t.Run("ESync references validation", func(t *testing.T) {
		cc := hwConfig.Spec.Profile.ClockChain

		if cc.CommonDefinitions == nil {
			t.Skip("No common definitions section")
		}

		// Collect eSync names
		esyncNames := make(map[string]bool)
		for _, esync := range cc.CommonDefinitions.ESyncDefinitions {
			esyncNames[esync.Name] = true
		}

		// Check that all eSync references are valid
		for _, subsystem := range cc.Structure {
			allPins := make(map[string]PinConfig)
			for label, config := range subsystem.DPLL.PhaseInputs {
				allPins[label] = config
			}
			for label, config := range subsystem.DPLL.PhaseOutputs {
				allPins[label] = config
			}
			for label, config := range subsystem.DPLL.FrequencyInputs {
				allPins[label] = config
			}
			for label, config := range subsystem.DPLL.FrequencyOutputs {
				allPins[label] = config
			}

			for label, config := range allPins {
				if config.ESyncConfigName != "" && !esyncNames[config.ESyncConfigName] {
					t.Errorf("Pin %s in subsystem %s references non-existent eSync: %s",
						label, subsystem.Name, config.ESyncConfigName)
				}
			}
		}
	})
}

func TestSourceTypeValidation(t *testing.T) {
	tests := []struct {
		name    string
		source  *SourceConfig
		wantErr bool
		errMsg  string
	}{
		{
			name:    "empty structure requires subsystem",
			source:  &SourceConfig{},
			wantErr: true,
			errMsg:  "subsystem must be specified",
		},
		{
			name: "ptpTimeReceiver without receivers",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypePTP,
			},
			wantErr: true,
			errMsg:  "ptpTimeReceivers must be specified",
		},
		{
			name: "ptpTimeReceiver with invalid receiver name",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypePTP,
				PTPTimeReceivers: []string{
					"eth0",
					"%@$bad**",
					"eth1",
				},
			},
			wantErr: true,
			errMsg:  "invalid PTP time receiver format",
		},
		{
			name: "valid ptpTimeReceiver",
			source: &SourceConfig{
				Subsystem:        "subsystem",
				SourceType:       SourceTypePTP,
				PTPTimeReceivers: []string{"eth0", "eth1"},
			},
			wantErr: false,
		},
		{
			name: "gnss without gnssConfig",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeGNSS,
			},
			wantErr: true,
			errMsg:  "gnssConfig must be specified when sourceType is gnss",
		},
		{
			name: "valid gnss with gnssConfig",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeGNSS,
				BoardLabel: "GNSS",
				GNSSConfig: &GNSSConfig{
					Init: GNSSInit{
						AntennaVoltage: true,
						Constellations: []ConstellationID{"GPS", "Galileo"},
						SurveyIn: GNSSSurveyParameters{
							ObservationTime: 300,
							Accuracy:        5,
						},
					},
					Match: &GNSSMatcher{
						TTYDevice: "/dev/gnss0",
					},
				},
			},
			wantErr: false,
		},
		{
			name: "valid gnss with USB device matcher",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeGNSS,
				BoardLabel: "GNSS",
				GNSSConfig: &GNSSConfig{
					Init: GNSSInit{},
					Match: &GNSSMatcher{
						USBDevice: &USBDevice{Vendor: "1546", Product: "01a9"},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "valid gnss with USB device path matcher",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeGNSS,
				BoardLabel: "GNSS",
				GNSSConfig: &GNSSConfig{
					Init: GNSSInit{},
					Match: &GNSSMatcher{
						USBDevice: &USBDevice{Vendor: "1546", Product: "01a9", Path: "2-1.4"},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "valid gnss with ACPI serial device matcher",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeGNSS,
				BoardLabel: "GNSS",
				GNSSConfig: &GNSSConfig{
					Init: GNSSInit{},
					Match: &GNSSMatcher{
						SerialDevice: &SerialDevice{
							ACPI: &ACPIDevice{HID: "INTC10EE", UID: "00"},
						},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "valid gnss with deprecated Ethernet interface matcher",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeGNSS,
				BoardLabel: "GNSS",
				GNSSConfig: &GNSSConfig{
					Init: GNSSInit{},
					Match: &GNSSMatcher{
						EthernetInterface: "eno1",
					},
				},
			},
			wantErr: false,
		},
		{
			name: "valid gnss with Ethernet device PCI matcher",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeGNSS,
				BoardLabel: "GNSS",
				GNSSConfig: &GNSSConfig{
					Init: GNSSInit{},
					Match: &GNSSMatcher{
						EthernetDevice: &EthernetDevice{PCIAddress: "0000:86:00.0"},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "valid gnss with Intel E810 PCI vendor and device ID matcher",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeGNSS,
				BoardLabel: "GNSS",
				GNSSConfig: &GNSSConfig{
					Init: GNSSInit{},
					Match: &GNSSMatcher{
						EthernetDevice: &EthernetDevice{VendorID: "8086", DeviceID: "159B"},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "valid gnss with Ethernet device permanent MAC matcher",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeGNSS,
				BoardLabel: "GNSS",
				GNSSConfig: &GNSSConfig{
					Init: GNSSInit{},
					Match: &GNSSMatcher{
						EthernetDevice: &EthernetDevice{PermanentMACAddress: "00:11:22:aa:bb:cc"},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "valid gnss with Ethernet device slot matcher",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeGNSS,
				BoardLabel: "GNSS",
				GNSSConfig: &GNSSConfig{
					Init: GNSSInit{},
					Match: &GNSSMatcher{
						EthernetDevice: &EthernetDevice{Slot: "2"},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "valid gnss with Ethernet device name matcher",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeGNSS,
				BoardLabel: "GNSS",
				GNSSConfig: &GNSSConfig{
					Init: GNSSInit{},
					Match: &GNSSMatcher{
						EthernetDevice: &EthernetDevice{Name: "ens2f0"},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "valid dpllPhaseLocked source",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeDPLL,
				BoardLabel: "DPLL",
			},
			wantErr: false,
		},
		{
			name: "unknown sourceType falls through default",
			source: &SourceConfig{
				Subsystem:  "subsystem",
				SourceType: SourceTypeID("future-type"),
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.source.Validate()
			if tt.wantErr {
				assert.Error(t, err)
				if tt.errMsg != "" {
					assert.Contains(t, err.Error(), tt.errMsg)
				}
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestClockChainValidation_EdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		config  *ClockChain
		wantErr bool
		errMsg  string
	}{
		{
			name: "empty structure",
			config: &ClockChain{
				Structure: []Subsystem{},
			},
			wantErr: true,
			errMsg:  "structure must contain at least one subsystem",
		},
		{
			name: "duplicate subsystem names",
			config: &ClockChain{
				Structure: []Subsystem{
					{Name: "test", DPLL: DPLL{NetworkInterface: "eth0"}},
					{Name: "test", DPLL: DPLL{NetworkInterface: "eth1"}},
				},
			},
			wantErr: true,
			errMsg:  "duplicate subsystem name",
		},
		{
			name: "source referencing non-existent subsystem",
			config: &ClockChain{
				Structure: []Subsystem{
					{Name: "subsys1", DPLL: DPLL{NetworkInterface: "eth0"}},
				},
				Behavior: &Behavior{
					Sources: []SourceConfig{
						{
							Name:       "source1",
							Subsystem:  "nonexistent",
							SourceType: SourceTypeDPLL,
							BoardLabel: "DPLL",
						},
					},
				},
			},
			wantErr: true,
			errMsg:  "references non-existent subsystem",
		},
		{
			name: "desired state referencing non-existent subsystem",
			config: &ClockChain{
				Structure: []Subsystem{
					{Name: "subsys1", DPLL: DPLL{NetworkInterface: "eth0"}},
				},
				Behavior: &Behavior{
					Sources: []SourceConfig{
						{
							Name:       "source1",
							Subsystem:  "subsys1",
							SourceType: SourceTypeDPLL,
							BoardLabel: "DPLL",
						},
					},
					Conditions: []Condition{
						{
							Name: "test condition",
							Triggers: []SourceState{
								{SourceName: "source1", ConditionType: "locked"},
							},
							DesiredStates: []DesiredState{
								{
									DPLL: &DPLLDesiredState{
										Subsystem:  "nonexistent",
										BoardLabel: "test",
									},
								},
							},
						},
					},
				},
			},
			wantErr: true,
			errMsg:  "references non-existent subsystem",
		},
		{
			name: "valid minimal config",
			config: &ClockChain{
				Structure: []Subsystem{
					{Name: "subsys1", DPLL: DPLL{NetworkInterface: "eth0"}},
				},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.Validate()
			if tt.wantErr {
				if err == nil {
					t.Errorf("Expected error containing %q, got nil", tt.errMsg)
				} else if tt.errMsg != "" && !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("Expected error containing %q, got %q", tt.errMsg, err.Error())
				}
			} else {
				if err != nil {
					t.Errorf("Unexpected error: %v", err)
				}
			}
		})
	}
}
