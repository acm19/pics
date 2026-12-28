STACK_NAME ?= pics-backup
TEMPLATE_FILE = s3-backup-bucket.yml
BUCKET_NAME ?=
ENABLE_VERSIONING ?= false
GLACIER_TRANSITION_DAYS ?= 30

.PHONY: deploy
deploy:
	@echo "Deploying CloudFormation stack: $(STACK_NAME)"
	@aws cloudformation deploy \
		--stack-name "$(STACK_NAME)" \
		--template-file "$(TEMPLATE_FILE)" \
		--parameter-overrides \
			"BucketName=$(BUCKET_NAME)" \
			"EnableVersioning=$(ENABLE_VERSIONING)" \
			"TransitionToGlacierDays=$(GLACIER_TRANSITION_DAYS)" \
		--no-fail-on-empty-changeset

.PHONY: empty-bucket
empty-bucket:
	@echo "Emptying S3 bucket..."
	@set -eu; \
	BUCKET_NAME="$$(aws cloudformation describe-stacks \
		--stack-name "$(STACK_NAME)" \
		--query 'Stacks[0].Outputs[?OutputKey==`BucketName`].OutputValue' \
		--output text)"; \
	if [ -z "$$BUCKET_NAME" ] || [ "$$BUCKET_NAME" = "None" ]; then \
		echo "Error: stack '$(STACK_NAME)' not found or bucket name output is empty" >&2; \
		exit 1; \
	fi; \
	DELETE_FILE="$$(mktemp)"; \
	trap 'rm -f "$$DELETE_FILE"' EXIT; \
	echo "Bucket name: $$BUCKET_NAME"; \
	echo "Deleting all object versions and delete markers..."; \
	while true; do \
		VERSIONS="$$(aws s3api list-object-versions \
			--bucket "$$BUCKET_NAME" \
			--max-items 1000 \
			--query '{Objects: Versions[].{Key:Key,VersionId:VersionId}, DeleteMarkers: DeleteMarkers[].{Key:Key,VersionId:VersionId}}' \
			--output json)"; \
		COUNT="$$(printf '%s' "$$VERSIONS" | python3 -c "import sys, json; data = json.load(sys.stdin); objs = ((data.get('Objects') or []) + (data.get('DeleteMarkers') or []))[:1000]; f = open(sys.argv[1], 'w'); json.dump({'Objects': objs, 'Quiet': True}, f); f.close(); print(len(objs))" "$$DELETE_FILE")"; \
		if [ "$$COUNT" -eq 0 ]; then \
			echo "No more objects to delete"; \
			break; \
		fi; \
		echo "Deleting batch of $$COUNT objects..."; \
		RESULT="$$(aws s3api delete-objects \
			--bucket "$$BUCKET_NAME" \
			--delete "file://$$DELETE_FILE" \
			--output json)"; \
		printf '%s' "$$RESULT" | python3 -c "import sys, json; raw = sys.stdin.read().strip(); errs = (json.loads(raw) if raw else {}).get('Errors') or []; sys.exit('Delete errors: ' + json.dumps(errs)) if errs else None"; \
	done; \
	echo "Bucket emptied successfully"

.PHONY: delete
delete:
	@echo "Deleting CloudFormation stack: $(STACK_NAME) (bucket is retained by DeletionPolicy: Retain)"
	@aws cloudformation delete-stack --stack-name "$(STACK_NAME)"
	@echo "Waiting for stack deletion..."
	@aws cloudformation wait stack-delete-complete --stack-name "$(STACK_NAME)"
	@echo "Stack deleted successfully"

.PHONY: status
status:
	@aws cloudformation describe-stacks \
		--stack-name "$(STACK_NAME)" \
		--query 'Stacks[0].StackStatus' \
		--output text

.PHONY: outputs
outputs:
	@aws cloudformation describe-stacks \
		--stack-name "$(STACK_NAME)" \
		--query 'Stacks[0].Outputs' \
		--output table

.PHONY: bucket-name
bucket-name:
	@aws cloudformation describe-stacks \
		--stack-name "$(STACK_NAME)" \
		--query 'Stacks[0].Outputs[?OutputKey==`BucketName`].OutputValue' \
		--output text

.PHONY: validate
validate:
	@echo "Validating CloudFormation template..."
	@aws cloudformation validate-template --template-body "file://$(TEMPLATE_FILE)"
	@echo "Template is valid"

.PHONY: help
help:
	@echo "Available targets:"
	@echo "  deploy              - Deploy or update the CloudFormation stack"
	@echo "  empty-bucket        - Destructively empty all objects/versions from the S3 bucket"
	@echo "  delete              - Delete the CloudFormation stack (retains S3 bucket)"
	@echo "  status              - Show stack status"
	@echo "  outputs             - Show stack outputs"
	@echo "  bucket-name         - Show bucket name only"
	@echo "  validate            - Validate the CloudFormation template"
	@echo ""
	@echo "Variables:"
	@echo "  STACK_NAME          - CloudFormation stack name (default: pics-backup)"
	@echo "  BUCKET_NAME         - S3 bucket name (default: auto-generated)"
	@echo "  ENABLE_VERSIONING   - Enable versioning (default: false)"
	@echo "  GLACIER_TRANSITION_DAYS - Days before Glacier Deep Archive transition (default: 30)"
	@echo ""
	@echo "Examples:"
	@echo "  make deploy"
	@echo "  make deploy BUCKET_NAME=my-backup-bucket"
	@echo "  make deploy ENABLE_VERSIONING=true"
	@echo "  make bucket-name"
	@echo "  make delete"
