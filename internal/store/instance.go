package store

// InstanceKey returns the key that tells this data directory apart from the
// others that work in the same project repository.
func (s *Store) InstanceKey() (string, error) {
	var key string
	err := s.db.QueryRow(`SELECT key FROM instance WHERE id = 1`).Scan(&key)
	return key, err
}
