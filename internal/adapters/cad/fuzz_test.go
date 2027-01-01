package cad

import "testing"

func FuzzSTL(f *testing.F) {
	f.Add([]byte("solid x\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid x\n"))
	f.Fuzz(func(_ *testing.T, data []byte) {
		if m, err := ReadSTL(data); err == nil {
			m.Report("x", 1)
		}
	})
}
