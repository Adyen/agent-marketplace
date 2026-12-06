package fsboundary

// OwnedPrivately reports whether the open directory belongs to the current
// principal. On Unix it is also private: no group or other permission bits
// are set. On Windows it compares the owner read from the handle with the
// current user; the private-access check there is the ACL policy still to be
// implemented, so the Windows answer covers ownership only.
func (d *Dir) OwnedPrivately() (bool, error) { return d.ownedPrivately() }
