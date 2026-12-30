package config

import "testing"

func TestSchoolBuckets(t *testing.T) {
	valid := `{"account_id":"abc","bucket":"two","access_key_id":"key","secret_access_key":"secret"}`
	cfg := schoolBuckets(R2Config{AccountID: "abc", Bucket: "main"}, []string{
		"R2_SCHOOL_ok=" + valid, "R2_SCHOOL_bad={", "R2_SCHOOL_broken={}",
		"R2_SCHOOL_main=" + valid,
		`R2_SCHOOL_duplicate={"account_id":"abc","bucket":"main","access_key_id":"x","secret_access_key":"y"}`,
	})
	if len(cfg) != 1 || cfg["ok"].Bucket != "two" {
		t.Fatal("invalid or conflicting bindings were accepted")
	}
	if len(schoolBuckets(R2Config{}, []string{"R2_SCHOOL_x=" + valid, "R2_SCHOOL_y=" + valid})) != 0 {
		t.Fatal("shared bucket accepted")
	}
}
