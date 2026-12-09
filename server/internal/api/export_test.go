package api

import "github.com/Bucifer6/amax-vms/server/internal/store"

func storeFastHash() { store.SetBcryptCostForTests(4) }
