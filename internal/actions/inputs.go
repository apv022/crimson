package actions

// The input schemas that several actions share: what a run, a study and a
// requirement are made of. inputs_test.go compares them with the Go types
// that they become.

import (
	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/study"
)

// value is a number, or text with a unit. Which unit fits is known only where
// it is used, so it is kept as given.
func value(doc string) *schema.Schema { return schema.Raw("", "number", "string").Doc(doc) }

const pathDoc = `Path in params; list items by name or index: mesh.size, loads[tip].force.2, overrides[control.kp].value`

func sweepSchema() *schema.Schema {
	return schema.Obj(
		schema.R("param", schema.Str("").Doc(pathDoc)),
		schema.F("values", &schema.Schema{Type: schema.Array, MaxItems: study.MaxRuns, Items: schema.Raw(""),
			Description: "One run each, as the parameter takes them. Either this, or from, to and steps"}),
		schema.F("from", value("First value, such as 1 or \"1 mm\"")),
		schema.F("to", value("Last value")),
		schema.F("steps", schema.Int("").Doc("Number of runs from from to to").Range(0, study.MaxRuns)),
		schema.F("log", schema.Bool("").Doc("Steps of equal ratio")),
	).Optional().Doc("One run for each value of one parameter. Not with optimize or then")
}

func optimizeSchema() *schema.Schema {
	return schema.Obj(
		schema.R("param", schema.Str("").Doc(pathDoc)),
		schema.R("from", value("Lower bound, such as 1 or \"1 mm\"")),
		schema.R("to", value("Upper bound")),
		schema.R("metric", schema.Str("").Doc("Metric to judge by")),
		schema.R("goal", schema.OneOf("", "min", "max", "target")),
		schema.F("target", value("The value that goal target aims at")),
		schema.F("runs", schema.Int("").Doc("At most this many runs; 20 without it")),
	).Optional().Doc("Search one parameter for the best metric. Not with sweep or then")
}

func convergenceSchema() *schema.Schema {
	return schema.Obj(
		schema.R("metric", schema.Str("").Doc("Metric whose order of convergence and error are wanted")),
		schema.F("size", schema.OneOf("", "h", "n").Doc("h (without it): smaller values are finer, as for an element size. n: larger values are finer, as for a count")),
	).Optional().Doc("Judges the resolution from a sweep over it")
}

func checkFields() []schema.Field {
	return []schema.Field{
		schema.F("name", schema.Str("").Doc("Short name for the report")),
		schema.R("metric", schema.Str("").Doc("A metric that the operation reports")),
		schema.R("op", schema.OneOf("", checks.Ops...).Doc("within and == take tolerance, 1 % without it; between takes [low, high]")),
		schema.R("value", schema.Raw("", "number", "string", "array").Doc("A number in the metric's unit, text with a unit (\"4.9 N*m\"), or [low, high] for between")),
		schema.F("tolerance", schema.Str("").Doc("Text: \"2 %\" of the value, or \"0.1 mm\"")),
		schema.F("source", schema.Str("").Doc("Where the value comes from: a formula or a citation")),
		schema.F("id", schema.Str("").Adv()),
		schema.F("text", schema.Str("").Adv().Doc("The requirement in words")),
	}
}

func checksSchema() *schema.Schema {
	return schema.ArrayOf("", schema.Obj(append(checkFields(), schema.F("study", schema.Str("").Adv().Doc("Only in requirements")))...)).
		Doc("Pass or fail rules on the metrics")
}

func requirementSchema() *schema.Schema {
	return schema.Obj(append(checkFields(), schema.R("study", schema.Str("").Doc("The study whose newest run is judged")))...)
}

func paramsSchema() *schema.Schema {
	return (&schema.Schema{Type: schema.Object}).OpenObj().
		Doc("The operation's own input. Its JSON Schema: capability with that operation")
}

func thenSchema() *schema.Schema {
	return &schema.Schema{Type: schema.Array, MaxItems: study.MaxStages, Description: "Further operations that run after this one",
		Items: schema.Obj(
			schema.R("id", schema.Str("").Doc("Lower-case letters, digits and hyphens; not "+study.FirstStage)),
			schema.F("title", schema.Str("").Adv()),
			schema.R("operation", schema.Str("")),
			schema.F("params", paramsSchema()),
			schema.F("from", schema.ArrayOf("", schema.Obj(
				schema.R("param", schema.Str("").Doc("Path in this stage's params, which must hold a nominal value there")),
				schema.F("stage", schema.Str("").Doc("An earlier stage; without it "+study.FirstStage+", the study's own run")),
				schema.R("metric", schema.Str("").Doc("The metric to copy, with its unit")),
			)).Doc("Metrics of earlier stages to copy into params")),
			schema.F("checks", checksSchema().As("as the checks of the study's own run")),
			schema.F("assumptions", schema.ArrayOf("", schema.Str("")).Adv()),
		)}
}

// studySchema is a study file, format crimson-study/1.
func studySchema() *schema.Schema {
	return schema.Obj(
		schema.F("format", schema.OneOf("", study.Format).Doc("Filled in when missing")),
		schema.F("title", schema.Str("")),
		schema.F("description", schema.Str("")),
		schema.R("operation", schema.Str("").Doc("An id from capabilities, such as robot.simulate")),
		schema.F("params", paramsSchema()),
		schema.F("sweep", sweepSchema()),
		schema.F("optimize", optimizeSchema()),
		schema.F("convergence", convergenceSchema()),
		schema.F("checks", checksSchema()),
		schema.F("assumptions", schema.ArrayOf("", schema.Str("")).Doc("What the study takes for granted, in words")),
		schema.F("then", thenSchema()),
		schema.F("id", schema.Str("").Adv().Doc("Ignored; the study action gives it")),
	)
}

// requirementsSchema is a requirements file, format crimson-requirements/1.
func requirementsSchema() *schema.Schema {
	return schema.Obj(
		schema.R("format", schema.OneOf("", requirementsFormat)),
		schema.R("requirements", schema.ArrayOf("", requirementSchema())),
	)
}

// paramsError says where the input of an operation is described.
func paramsError(c *Call, spec op.Spec, err error) error {
	if !guided(c.Actor, c.Args) {
		return err
	}
	msg := err.Error()
	if se, ok := err.(*schema.Error); ok && se.Path != "" {
		msg = "params." + msg
	} else {
		msg = "params: " + msg
	}
	return Errorf("bad_request", "%s; capability with operation %q has the input schema", msg, spec.ID)
}
