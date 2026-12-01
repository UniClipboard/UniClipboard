package main
import (
 "database/sql"
 "os"
 "github.com/uniclipboard/unic/internal/v1migration/v1fixture"
)
func main() {
 for _, name := range []string{"fixture-partial","fixture-repaired"} {
  _, path, fixture, err := v1fixture.Build(os.Args[1]+"/"+name)
  if err != nil { panic(err) }
  if err:=os.WriteFile(os.Args[1]+"/fixture-pass.txt",[]byte(fixture.Passphrase),0600); err!=nil {panic(err)}
  if name=="fixture-repaired" {
   db, err := sql.Open("sqlite",path); if err!=nil {panic(err)}
   _, err = db.Exec("INSERT INTO clipboard_snapshot_representation VALUES('rep-bad','event-bad','text/plain','text/plain',?,NULL,9)",[]byte(fixture.Repaired))
   if err!=nil {panic(err)}
   if err:=db.Close(); err!=nil {panic(err)}
  }
 }
}
