package model

import "errors"

// Compile reads the experiment file at path, applies the overrides, reads the
// model and everything else it names, checks it and builds the compiled form.
// A missing or contradictory value that decides behaviour is an error.
//
// The signature is fixed; the import-formats work implements it.
func Compile(read Reader, path string, overrides []Override) (*Compiled, error) {
	return nil, errors.New("experiment compiler not implemented yet")
}

// Linked lists the project files that the experiment file at path refers to,
// directly or through its model: the model, meshes, circuits, controller.
// The experiment file itself is not listed.
//
// The signature is fixed; the import-formats work implements it.
func Linked(read Reader, path string) ([]string, error) {
	return nil, errors.New("experiment compiler not implemented yet")
}
