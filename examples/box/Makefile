# The apps' secrets, encrypted here with age to the box and its readers
# (README.md, Secrets; bin/secrets says more). Needs age.
#   make secret APP=example VAR=DATABASE_URL [BOX=deploy.example.com]
#     a box's first secret also takes BOX_KEY=$(ssh root@<your box> moteld box key)
#   make secrets [BOX=…]
#   make secret-show APP=example VAR=DATABASE_URL [IDENTITY=~/.ssh/id_ed25519]
#   make rekey [BOX=…] [BOX_KEY=…]
#   make secrets-import APP=example [BOX=…] < example.env
# A signer is added with the motel client, motel signer add; the boxes
# are checked with bin/check (README.md).

.PHONY: secret secrets secret-show rekey secrets-import

secret:
	APP="$(APP)" VAR="$(VAR)" BOX="$(BOX)" BOX_KEY="$(BOX_KEY)" bin/secrets set

secrets:
	BOX="$(BOX)" bin/secrets list

secret-show:
	APP="$(APP)" VAR="$(VAR)" BOX="$(BOX)" IDENTITY="$(IDENTITY)" bin/secrets show

rekey:
	BOX="$(BOX)" BOX_KEY="$(BOX_KEY)" IDENTITY="$(IDENTITY)" bin/secrets rekey

secrets-import:
	APP="$(APP)" BOX="$(BOX)" BOX_KEY="$(BOX_KEY)" bin/secrets import
