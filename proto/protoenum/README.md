# protoenum

Projects a generated protobuf enum into the full proto value names its consumers exchange, such as an OpenAPI enum, a structured-output vocabulary or a list filter, and resolves those names back to enum values. [docs/proto.md](../../docs/proto.md) says why the zero value is withheld by default here and listed by default in protoschema.

## Configuration

None. `protoenum` is a set of plain functions over generated enum types, with nothing for an operator to set.

## Exported Members

| Name | Description |
|------|-------------|
| Enum | The constraint a generated protobuf enum type satisfies: an int32 with a Descriptor method. |
| Vocabulary | One enum's admitted value names, in enum order, and the lookup back to each value. It never changes once built, so it's safe to share and to read concurrently. |
| Project | Builds the Vocabulary of an enum. Without options the zero value is withheld; an option replaces that rule, and the last one given decides. |
| Option | Replaces the rule deciding which values of an enum a projection admits. It's typed by the enum, so a predicate written for one enum can't be passed to another's projection. |
| IncludingZero | Admits every value, zero included, for consumers that publish every value the wire accepts. |
| Permitting | Admits exactly the values a caller-written predicate accepts, zero included if it accepts zero. |
| Vocabulary.Values | Returns a copy of the admitted names in enum order. |
| Vocabulary.Lookup | Resolves a name to its value. A withheld, unknown or differently cased name returns the zero value and false. |
| Names | Returns every value name of an enum descriptor in declaration order, zero included, for a caller without the enum's Go type. |

## Usage

### Standalone

Names are the full proto value names, exactly as declared in the `.proto` file: nothing is lowercased or stripped of a prefix. Given:

```protobuf
enum Status {
  STATUS_UNSPECIFIED = 0;
  STATUS_ACTIVE = 1;
  STATUS_PAUSED = 2;
  STATUS_DELETED = 3;
}
```

A projection made without options withholds the zero value, so a vocabulary offered to a client, such as a model's structured output, never offers the unset value:

```go
statuses := protoenum.Project[pb.Status]()

statuses.Values() // [STATUS_ACTIVE STATUS_PAUSED STATUS_DELETED]
```

An OpenAPI enum or a list filter publishes every value the wire accepts, zero included, so it projects with `IncludingZero`, and parses a client's filter value with `Lookup`:

```go
statuses := protoenum.Project(protoenum.IncludingZero[pb.Status]())

status, ok := statuses.Lookup(r.URL.Query().Get("status"))
if !ok {
	return ErrUnknownStatus
}
```

`Lookup` compares names exactly, so `status_active`, an unknown name and the empty string all fail. Build a projection once, as a field or at startup, and share it: `Values` returns a copy, so a caller can't change it for anyone else.

To decide value by value, pass `Permitting` a predicate written as an exhaustive switch. The `exhaustive` linter then flags the switch when a value is added to the enum, so the new value can't reach clients before someone decides whether it should:

```go
func isPublic(s pb.Status) bool {
	switch s {
	case pb.Status_STATUS_ACTIVE, pb.Status_STATUS_PAUSED:
		return true
	case pb.Status_STATUS_UNSPECIFIED, pb.Status_STATUS_DELETED:
		return false
	default:
		return false
	}
}

public := protoenum.Project(protoenum.Permitting(isPublic))
```

`Permitting` replaces the default rule rather than narrowing it: the predicate alone decides whether zero is admitted. Options are typed by the enum, so passing a predicate for another enum fails to compile:

```go
// cannot use protoenum.Permitting(isPublicKind) (value of type protoenum.Option[pb.Kind])
// as protoenum.Option[pb.Status] value in argument to protoenum.Project[pb.Status]
protoenum.Project[pb.Status](protoenum.Permitting(isPublicKind))
```

A caller that holds only a descriptor, such as one walking a message's fields, lists every name with `Names`:

```go
names := protoenum.Names(field.Enum()) // zero included
```

### With fx

`protoenum` has no Module: it holds no state and needs no wiring. Call it directly, and keep a projection a component uses as one of its fields:

```go
type Handler struct {
	statuses protoenum.Vocabulary[pb.Status]
}

func NewHandler() *Handler {
	return &Handler{statuses: protoenum.Project(protoenum.IncludingZero[pb.Status]())}
}
```
