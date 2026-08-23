# Two stages, and deliberately no Node stage.
#
# templ generates plain Go, and the generated *_templ.go files are committed, so
# the image build needs the templ CLI exactly as much as it needs a JavaScript
# toolchain: not at all. codegen.yml is what keeps the committed output honest.
#
# Digests are pinned rather than tags. Renovate bumps them as reviewable PRs,
# which is the difference between "the base image changed" being a commit and
# being a mystery.

FROM golang:1.26@sha256:45a5f7a810238aabcbad211d70b9ae082022d96f7c7259e94041ad1b933575ac AS build

WORKDIR /src

# Dependencies first, in their own layer, so editing a handler does not
# re-download the module graph.
COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ cmd/
COPY internal/ internal/
COPY static/ static/

# CGO_ENABLED=0 is what makes the distroless static base below viable: no libc
# to link against at runtime. -trimpath keeps build paths out of the binary, and
# -s -w drop the symbol and DWARF tables.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/job-track ./cmd/job-track

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

COPY --from=build /out/job-track /job-track

# The stylesheet, the script and htmx are embedded in the binary, so there is
# nothing else to copy and no volume to mount. The SQL migrations are embedded
# too, which is what lets the init container run `-migrate` off the same image.
EXPOSE 8080
USER nonroot:nonroot

ENTRYPOINT ["/job-track"]
