# gridctl uses Task (https://taskfile.dev); tasks live in Taskfile.yml.
# The make targets were removed. Every goal prints a pointer and fails.

.PHONY: refuse
refuse:
	@echo "gridctl uses Task (https://taskfile.dev); run 'task --list'" >&2; exit 1

Makefile: ;

%: refuse ;

# Goals that match a built-in implicit rule (foo.o, main.c) skip the
# catch-all above and land here.
.DEFAULT:
	@echo "gridctl uses Task (https://taskfile.dev); run 'task --list'" >&2; exit 1
