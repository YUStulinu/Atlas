package cache

import "testing"

func TestLRUAndDisk(t *testing.T) {
	dir := t.TempDir()
	c := New(2, dir)
	c.Put("a", "1")
	c.Put("b", "2")
	c.Get("a")
	c.Put("c", "3") // b is the least recently used
	if c.Len() != 2 {
		t.Fatal("bounded")
	}
	if _, ok := c.items["b"]; ok {
		t.Fatal("the least recently used left memory")
	}
	if v, ok := c.Get("b"); !ok || v != "2" {
		t.Fatal("but it is still on disk")
	}
	fresh := New(10, dir)
	if v, ok := fresh.Get("c"); !ok || v != "3" {
		t.Fatal("survives a restart")
	}
	if Key("x", "y") == Key("xy") {
		t.Fatal("keys separate their parts")
	}
}
