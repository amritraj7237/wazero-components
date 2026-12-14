package values

import (
	"context"
	"fmt"
	"github.com/amritraj7237/wazero-components/host"
	"github.com/amritraj7237/wazero-components/types"
	"github.com/amritraj7237/wazero-components/witgen"
)

type Option0 struct{ Value *string }

func (v Option0) ComponentValue() any {
	if v.Value == nil {
		return types.Variant{Case: "none"}
	}
	return types.Variant{Case: "some", Value: witgen.Argument(*v.Value)}
}
func (v *Option0) SetComponentValue(x any) error {
	tag := types.AsVariant(x, false)
	switch tag.Case {
	case "none":
		v.Value = nil
		return nil
	case "some":
		value, err := witgen.Result[string](tag.Value, nil)
		if err == nil {
			v.Value = &value
		}
		return err
	default:
		return fmt.Errorf("invalid Option0 case %q", tag.Case)
	}
}

type Row struct {
	Item Option0 `wit:"item"`
}

type Choice struct {
	Case         string
	PayloadSmall float32
	PayloadLarge uint64
}

func (v Choice) ComponentValue() any {
	tag := types.Variant{Case: v.Case}
	switch v.Case {
	case "small":
		tag.Value = witgen.Argument(v.PayloadSmall)
	case "large":
		tag.Value = witgen.Argument(v.PayloadLarge)
	}
	return tag
}
func (v *Choice) SetComponentValue(x any) error {
	tag := types.AsVariant(x, false)
	switch tag.Case {
	case "small":
		payload, err := witgen.Result[float32](tag.Value, nil)
		if err == nil {
			*v = Choice{Case: tag.Case, PayloadSmall: payload}
		}
		return err
	case "large":
		payload, err := witgen.Result[uint64](tag.Value, nil)
		if err == nil {
			*v = Choice{Case: tag.Case, PayloadLarge: payload}
		}
		return err
	default:
		return fmt.Errorf("invalid Choice case %q", tag.Case)
	}
}

type State string

const StateReady State = "ready"
const StateDone State = "done"

type PermissionsFlag string
type Permissions []PermissionsFlag

const PermissionsFlagRead PermissionsFlag = "read"
const PermissionsFlagWrite PermissionsFlag = "write"
const PermissionsFlagSync PermissionsFlag = "sync"

type Tuple7 struct {
	Item0 string `wit:"0"`
	Item1 uint32 `wit:"1"`
}

type Result8 struct {
	OK    bool
	Value string
	Error uint32
}

func (v Result8) ComponentValue() any {
	if v.OK {
		return types.Variant{Case: "ok", Value: witgen.Argument(v.Value)}
	}
	return types.Variant{Case: "err", Value: witgen.Argument(v.Error)}
}
func (v *Result8) SetComponentValue(x any) error {
	tag := types.AsVariant(x, false)
	switch tag.Case {
	case "ok":
		value, err := witgen.Result[string](tag.Value, nil)
		if err == nil {
			*v = Result8{OK: true, Value: value}
		}
		return err
	case "err":
		value, err := witgen.Result[uint32](tag.Value, nil)
		if err == nil {
			*v = Result8{Error: value}
		}
		return err
	default:
		return fmt.Errorf("invalid Result8 case %q", tag.Case)
	}
}

type Sample struct {
	Boolean     bool        `wit:"boolean"`
	SEight      int8        `wit:"s-eight"`
	UEight      uint8       `wit:"u-eight"`
	SSixteen    int16       `wit:"s-sixteen"`
	USixteen    uint16      `wit:"u-sixteen"`
	SThirtyTwo  int32       `wit:"s-thirty-two"`
	UThirtyTwo  uint32      `wit:"u-thirty-two"`
	SSixtyFour  int64       `wit:"s-sixty-four"`
	USixtyFour  uint64      `wit:"u-sixty-four"`
	FThirtyTwo  float32     `wit:"f-thirty-two"`
	FSixtyFour  float64     `wit:"f-sixty-four"`
	Letter      rune        `wit:"letter"`
	Text        string      `wit:"text"`
	Bytes       []uint8     `wit:"bytes"`
	Rows        []Row       `wit:"rows"`
	Pair        Tuple7      `wit:"pair"`
	Selected    Choice      `wit:"selected"`
	State       State       `wit:"state"`
	Result      Result8     `wit:"result"`
	Permissions Permissions `wit:"permissions"`
}

type Values struct {
	instance *host.Instance
	prefix   string
}

func NewValues(instance *host.Instance, interfaceName ...string) *Values {
	name := ""
	if len(interfaceName) != 0 {
		name = interfaceName[0]
	}
	if name != "" {
		name += "#"
	}
	return &Values{instance: instance, prefix: name}
}
func (c *Values) Identity(ctx context.Context, sample Sample) (Sample, error) {
	return witgen.Result[Sample](c.instance.Call(ctx, c.prefix+"identity", witgen.Argument(sample)))
}
