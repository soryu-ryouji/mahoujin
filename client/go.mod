module mahoujin/client

go 1.24.0

require github.com/BurntSushi/toml v1.4.0

require mahoujin/contracts v0.0.0

replace mahoujin/contracts => ../contracts

require mahoujin/logging v0.0.0

replace mahoujin/logging => ../logging
